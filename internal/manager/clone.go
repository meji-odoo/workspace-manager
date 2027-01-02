package manager

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// New workspaces get, per repository, a clone of their own made with `git clone --shared`: a small
// .git (branches, HEAD, index) that reads the object store of the main clone. Branches are per
// workspace, so the same branch (master, say) can be checked out in every workspace at once, which
// linked worktrees do not allow. The main clone is the remote "local"; its other remotes are copied,
// so fetch and push go to the same places.

const localRemote = "local"

// cloneRepo creates the clone of r.Source at r.Path and checks out what r.Mode asks for. A failed
// attempt leaves no clone behind, so Retry starts it again.
func cloneRepo(ctx context.Context, r Repo, pr string) error {
	if r.Mode == "auto" {
		var err error
		if r, err = automaticCheckout(ctx, r); err != nil {
			return err
		}
	}
	if _, err := git(ctx, filepath.Dir(r.Path), "clone", "--quiet", "--shared", "--no-checkout", "--origin", localRemote, "--", r.Source, r.Path); err != nil {
		return err
	}
	// git clone made a local copy of the branch the main clone has checked out; it is dropped once
	// the requested checkout is done, unless that is the branch asked for.
	initial, _ := git(ctx, r.Path, "symbolic-ref", "--quiet", "--short", "HEAD")
	initial = strings.TrimSpace(initial)
	err := checkoutClone(ctx, r, pr)
	if err != nil {
		_ = os.RemoveAll(r.Path)
		return err
	}
	if current, _ := git(ctx, r.Path, "branch", "--show-current"); initial != "" && strings.TrimSpace(current) != initial {
		_, _ = git(ctx, r.Path, "branch", "--quiet", "-D", "--", initial)
	}
	return nil
}

func checkoutClone(ctx context.Context, r Repo, pr string) error {
	if err := copyRemotes(ctx, r); err != nil {
		return err
	}
	// The remote-tracking ref of the base (odoo/master, say) as the main clone knows it, without the network.
	copyRef(ctx, r, "refs/remotes/"+r.Remote+"/"+r.Base)
	switch r.Mode {
	case "local":
		if err := copyBranch(ctx, r, r.Branch); err != nil {
			return err
		}
		_, err := git(ctx, r.Path, "checkout", "--quiet", r.Branch)
		return err
	case "base":
		exists, err := localBranch(ctx, r.Source, r.Base)
		if err != nil {
			return err
		}
		if exists {
			if err = copyBranch(ctx, r, r.Base); err != nil {
				return err
			}
			_, err = git(ctx, r.Path, "checkout", "--quiet", r.Base)
			return err
		}
		if err = ensureBase(ctx, Repo{Name: r.Name, Source: r.Path, Remote: r.Remote, Base: r.Base}); err != nil {
			return err
		}
		remoteRef := r.Remote + "/" + r.Base
		if r.Remote != "" {
			if _, err = git(ctx, r.Path, "rev-parse", "--verify", "--quiet", "refs/remotes/"+remoteRef); err == nil {
				_, err = git(ctx, r.Path, "checkout", "--quiet", "--track", "-b", r.Base, remoteRef)
				return err
			}
		}
		return checkoutRevision(ctx, r, "--detach")
	case "new":
		if err := ensureBase(ctx, Repo{Name: r.Name, Source: r.Path, Remote: r.Remote, Base: r.Base}); err != nil {
			return err
		}
		return checkoutRevision(ctx, r, "-b", r.Branch)
	case "detached", "":
		if err := ensureBase(ctx, Repo{Name: r.Name, Source: r.Path, Remote: r.Remote, Base: r.Base}); err != nil {
			return err
		}
		return checkoutRevision(ctx, r, "--detach")
	case "remote":
		if r.Remote == "" {
			return errors.New("a configured remote is required")
		}
		from := r.Base
		if from == "" {
			from = r.Branch
		}
		ref := "refs/remotes/" + r.Remote + "/" + from
		if _, err := git(ctx, r.Path, "fetch", "--quiet", "--", r.Remote, "refs/heads/"+from+":"+ref); err != nil {
			return err
		}
		_, err := git(ctx, r.Path, "checkout", "--quiet", "--track", "-b", r.Branch, r.Remote+"/"+from)
		return err
	case "pr":
		repo, num, err := pullURL(pr)
		if err != nil {
			return err
		}
		ref := "refs/workspace-manager/pulls/" + num
		if _, err = git(ctx, r.Path, "fetch", "--quiet", "--", githubGit+repo+".git", "+refs/pull/"+num+"/head:"+ref); err != nil {
			return err
		}
		// -B: git clone already made a local copy of the branch the main clone has checked out, which is
		// often the pull request's own branch. The pull request's commits replace that copy in this clone.
		_, _ = git(ctx, r.Path, "config", "--remove-section", "branch."+r.Branch)
		_, err = git(ctx, r.Path, "checkout", "--quiet", "-B", r.Branch, ref)
		return err
	}
	return errors.New("unknown repository checkout mode")
}

func checkoutRevision(ctx context.Context, r Repo, flags ...string) error {
	rev, err := revision(ctx, Repo{Name: r.Name, Source: r.Path, Remote: r.Remote}, r.Base)
	if err != nil {
		return err
	}
	_, err = git(ctx, r.Path, append(append([]string{"checkout", "--quiet"}, flags...), rev)...)
	return err
}

// copyRemotes gives the clone the remotes of the main clone (URLs, push URLs and refspecs).
func copyRemotes(ctx context.Context, r Repo) error {
	out, err := git(ctx, r.Source, "config", "--get-regexp", `^remote\.`)
	if err != nil {
		return nil // no remote configured
	}
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		key, value, ok := strings.Cut(line, " ")
		if !ok || strings.HasPrefix(key, "remote."+localRemote+".") {
			continue
		}
		if _, err = git(ctx, r.Path, "config", "--add", key, value); err != nil {
			return err
		}
	}
	return nil
}

// copyRef copies one ref of the main clone, if it exists there. Objects are shared, so nothing is copied but the ref.
func copyRef(ctx context.Context, r Repo, ref string) {
	if !strings.HasPrefix(ref, "refs/remotes/") || strings.HasSuffix(ref, "/") {
		return
	}
	if _, err := git(ctx, r.Source, "rev-parse", "--verify", "--quiet", ref); err != nil {
		return
	}
	_, _ = git(ctx, r.Path, "fetch", "--quiet", "--no-tags", "--", localRemote, "+"+ref+":"+ref)
}

// copyBranch copies a branch of the main clone with its upstream settings, and the upstream ref itself.
func copyBranch(ctx context.Context, r Repo, branch string) error {
	// --update-head-ok: the branch may be the one git clone made current.
	if _, err := git(ctx, r.Path, "fetch", "--quiet", "--no-tags", "--update-head-ok", "--", localRemote, "+refs/heads/"+branch+":refs/heads/"+branch); err != nil {
		return err
	}
	// git clone sets the branch the main clone has checked out to track "local"; keep only the main clone's settings.
	_, _ = git(ctx, r.Path, "config", "--remove-section", "branch."+branch)
	out, err := git(ctx, r.Source, "config", "--get-regexp", `^branch\.`+regexpQuote(branch)+`\.`)
	if err != nil {
		return nil // no upstream
	}
	remote, merge := "", ""
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		key, value, ok := strings.Cut(line, " ")
		if !ok {
			continue
		}
		if _, err = git(ctx, r.Path, "config", "--add", key, value); err != nil {
			return err
		}
		switch strings.TrimPrefix(key, "branch."+branch+".") {
		case "remote":
			remote = value
		case "merge":
			merge = value
		}
	}
	if remote != "" && remote != "." && strings.HasPrefix(merge, "refs/heads/") {
		copyRef(ctx, r, "refs/remotes/"+remote+"/"+strings.TrimPrefix(merge, "refs/heads/"))
	}
	return nil
}

func regexpQuote(s string) string {
	var b strings.Builder
	for _, c := range s {
		if strings.ContainsRune(`\.+*?()|[]{}^$`, c) {
			b.WriteRune('\\')
		}
		b.WriteRune(c)
	}
	return b.String()
}

// isClone tells a workspace clone (its own .git folder) from a linked worktree (a .git file).
func isClone(path string) bool {
	info, err := os.Lstat(filepath.Join(path, ".git"))
	return err == nil && info.IsDir()
}

// unpushedWork lists commits of a clone's branches that exist nowhere else: not on any remote and not in
// the main clone. Deleting the clone would lose them.
func unpushedWork(ctx context.Context, r Repo) (string, error) {
	// Refresh what the main clone has, so commits already there count as saved.
	_, _ = git(ctx, r.Path, "fetch", "--quiet", "--no-tags", "--prune", "--", localRemote)
	out, err := git(ctx, r.Path, "log", "--branches", "--not", "--remotes", "--format=%h", "-n", "50")
	if err != nil {
		return "", err
	}
	if n := len(strings.Fields(out)); n > 0 {
		return fmt.Sprintf("%s has %d commit(s) on its branches that are not pushed or in the main clone", r.Name, n), nil
	}
	return "", nil
}
