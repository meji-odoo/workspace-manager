export type Repo = { Name: string; Branch: string; Base: string; Remote: string; Path: string; Mode: string };
export type Workspace = {
  ID: string; Name: string; Task: string; Base: string; Branch: string; Path: string; Python: string;
  Database: string; Modules: string; Prompt: string; DBMode: string; DBSource: string;
  PR: string; RunbotURL: string; TestTags: string; Status: string;
  HTTP: number; Gevent: number; Position: number; Demo: boolean; DBManaged: boolean;
  Open: boolean; Pinned: boolean; Archived: boolean; AutoServer: boolean; AutoClaude: boolean;
  Repos: Repo[]; Args: string[]; Conversations: string[];
};
export type Settings = {
  Community: string; Enterprise: string; Upgrade: string; UpgradeUtil: string; Root: string; Python: string; Shell: string;
  Claude: string; Editor: string; Browser: string; Base: string; Remote: string; PushRemote: string;
  DBHost: string; DBPort: string; DBUser: string; Theme: string; Modules: string; HTTPStart: number; GeventStart: number; TextSize: number;
  BranchSuffix: string; Accent: string; Background: string; BackgroundStrength: number; GitHubToken: string; BackgroundFetch: string;
  ClaudeArgs: string[]; OdooArgs: string[];
};
export type State = { Active: string; Settings: Settings; Workspaces: Workspace[]; Templates: Workspace[] };
export type BranchInfo = { Name: string; Exists: boolean; CheckedOut: string };
export type RepoDiff = { Name: string; Files: number; Added: number; Removed: number; Untracked: number; Commits: number };
export type DiffSummary = { Files: number; Added: number; Removed: number; Untracked: number; Commits: number; Repos: RepoDiff[] | null; BranchChanged?: boolean };
export type Term = { Key: string; Kind: string; Conversation: string };
export type TerminalEvent = { Key: string; Data: string | null; Exited: boolean };
export type LogEvent = { ID: string; Kind: string; Text: string; Exited: boolean };
export type Status = { Running: boolean; PID: number; Started: string; HTTP?: number; Gevent?: number };
export type RecordData = { id?: number; description?: string; display_name?: string; name?: string; state?: string; result?: string; global_state?: string; global_result?: string; logs?: { canonical_tag?: string; message?: string; level?: string; known_error?: { id?: number } }[]; contents?: { canonical_tag?: string; content?: string }[]; children?: RecordData[]; slots?: Slot[]; commits?: { repo: string; sha: string }[]; create_date?: string; build_time?: number; config?: string };
export type Slot = { build?: RecordData | false; trigger?: { id: number; name: string; purpose?: string }; skipped?: boolean; manual?: boolean };
export type Report = { URL: string; ID: string; Kind: string; Refreshed: string; CommitVerification: string; Record: RecordData; Parent?: RecordData; RelatedBuild?: RecordData };
export type Skill = { Name: string; Description: string; Source: 'personal' | 'project' | 'community'; Path: string; Target: string; Editable: boolean };
export type Proof = { Result: 'Reproduced' | 'Not reproduced' | 'Could not run'; Note: string; Updated: string; Files: string[] | null };
export type Finding = { ID: string; Repo: string; File: string; Line: number; Severity: 'critical' | 'high' | 'medium' | 'low'; Title: string; Detail: string; Suggestion: string; Proof: Proof | null };
export type PRComment = { Author: string; Body: string; URL: string; Created: string; State: string };
export type PRThread = { Path: string; DiffHunk: string; Line: number; Resolved: boolean; Outdated: boolean; Comments: PRComment[] | null };
export type PRComments = { Repo: string; URL: string; Title: string; State: string; Branch: string; Number: number; Threads: PRThread[] | null; Comments: PRComment[] | null };
export type SelfReviewResult = { Ready: boolean; Updated: string; Findings: Finding[] | null };
export type Usage = { ID: string; Folder: number; Database: number };
export type BaseUpdate = { Report: string; Modules: string[] | null; Conflict: string; Files: string[] | null };
export type FetchStatus = { Last: string; Report: string; Error: string; Running: boolean };
export type ForwardPort = { Repo: string; URL: string; Title: string; Branch: string; Base: string; Number: number; Files: string[] | null };
export type Update = { Current: string; Latest: string; Available: boolean; Installable: boolean; URL: string; Notes: string; Published: string };

type API = {
  Snapshot(): Promise<State>;
  SaveSettings(s: Settings): Promise<void>;
  Create(w: Partial<Workspace>): Promise<Workspace>;
  Branches(branch: string): Promise<BranchInfo[]>;
  UpgradeUtil(): Promise<string>;
  Retry(id: string): Promise<Workspace>;
  Tab(id: string, name: string, action: string, position: number): Promise<void>;
  Reorder(ids: string[]): Promise<void>;
  Template(w: Partial<Workspace>, remove: boolean): Promise<void>;
  Delete(id: string, force: boolean): Promise<void>;
  Start(id: string, action: string, value: string): Promise<void>;
  Stop(id: string, kind: string): Promise<void>;
  Command(id: string, action: string, value: string): Promise<string[]>;
  Config(id: string, contents: string, write: boolean): Promise<string>;
  ServerStatus(id: string, kind: string): Promise<Status>;
  Log(id: string, kind: string, clear: boolean): Promise<string>;
  Terminal(id: string, kind: string, target: string, prompt: string): Promise<Term>;
  TerminalInput(key: string, data: string): Promise<void>;
  TerminalResize(key: string, rows: number, cols: number): Promise<void>;
  TerminalClose(key: string): Promise<void>;
  DeleteConversation(id: string, conversation: string): Promise<void>;
  Git(id: string, name: string, action: string, value: string): Promise<string>;
  OpenResource(id: string, kind: string): Promise<void>;
  OpenOdoo(id: string, debug: string): Promise<void>;
  DiskUsage(): Promise<Usage[] | null>;
  Skills(): Promise<Skill[] | null>;
  SkillText(path: string): Promise<string>;
  SaveSkill(name: string, text: string): Promise<Skill>;
  DeleteSkill(path: string): Promise<void>;
  StartSelfReview(id: string, skills: string[]): Promise<string>;
  SelfReview(id: string): Promise<SelfReviewResult>;
  ShowFinding(id: string, finding: string, kind: string, note: string): Promise<string>;
  ShowFindings(id: string, findings: string[], kind: string, note: string): Promise<string>;
  OpenReviewOutput(id: string, name: string): Promise<void>;
  MediaAddress(): Promise<string>;
  PullRequestComments(id: string): Promise<PRComments[] | null>;
  SaveBackground(dataURL: string): Promise<void>;
  Background(): Promise<string>;
  Link(id: string, pr: string, runbot: string, tags: string): Promise<void>;
  PullRequest(url: string): Promise<{ title: string; body: string; headRefName: string; baseRefName: string; headRefOid: string; state: string; reviewDecision: string; statusCheckRollup: unknown; comments: unknown; reviews: unknown }>;
  Runbot(url: string, head: string): Promise<Report>;
  RunbotBranch(id: string): Promise<Report>;
  RunbotBatch(id: string, batch: string): Promise<Report>;
  RunbotBatches(id: string): Promise<RecordData[] | null>;
  DiffStats(id: string): Promise<DiffSummary>;
  FetchBase(id: string): Promise<string>;
  ChangedModules(id: string): Promise<string[] | null>;
  UpdateFromBase(id: string): Promise<BaseUpdate>;
  AbortRebase(id: string, repo: string): Promise<void>;
  FetchAllBases(): Promise<string>;
  BackgroundFetchStatus(): Promise<FetchStatus>;
  ForwardPorts(): Promise<ForwardPort[] | null>;
  Notify(title: string, body: string): Promise<void>;
  Database(id: string, action: string, path: string, confirm: string): Promise<string>;
  Ports(id: string, http: number, gevent: number): Promise<void>;
  Version(): Promise<string>;
  CheckUpdate(): Promise<Update>;
  InstallUpdate(): Promise<string>;
};
declare global {
  interface Window {
    go: { manager: { Manager: API }; main: { App: { Restart(): Promise<void> } } };
    runtime: { EventsOn(name: string, cb: (value: never) => void): () => void; BrowserOpenURL(url: string): void; ClipboardSetText(text: string): Promise<boolean> };
  }
}
export const api = () => window.go.manager.Manager;
export const restartApp = () => window.go.main.App.Restart();
export function listen<T>(name: string, callback: (value: T) => void) {
  return window.runtime.EventsOn(name, callback);
}
export function copy(value: string) { return window.runtime.ClipboardSetText(value); }
export function lines(s: string) { return s.split(/\r?\n/).map(x => x.trim()).filter(Boolean); }
export function discoverRunbot(pr: unknown): string {
  const rx = /https:\/\/runbot\.odoo\.com\/[^\s"'<>\\)]+/g;
  const links = (JSON.stringify(pr) ?? '').match(rx) ?? [];
  return links.find(x => /\/build\/[1-9][0-9]*(?:\D|$)/.test(x))
    ?? links.find(x => /\/(batch|error)\/[1-9][0-9]*(?:\D|$)/.test(x)) ?? '';
}
