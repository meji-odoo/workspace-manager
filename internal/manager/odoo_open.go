package manager

import (
	"errors"
	"fmt"
	"os/exec"
)

// debugModes are the values of Odoo's ?debug= parameter offered by Open Odoo.
var debugModes = map[string]bool{"": true, "1": true, "assets": true, "tests": true}

// odooPort is the HTTP port of the workspace's server: the one chosen when it started, else the saved one.
func (m *Manager) odooPort(w Workspace) int {
	if status := m.ServerStatus(w.ID, "server"); status.Running && status.HTTP != 0 {
		return status.HTTP
	}
	return w.HTTP
}

// odooURL is the address Open Odoo opens: the server's root, or /web with a debug mode.
func odooURL(port int, debug string) string {
	if debug == "" {
		return fmt.Sprintf("http://localhost:%d", port)
	}
	return fmt.Sprintf("http://localhost:%d/web?debug=%s", port, debug)
}

// OpenOdoo opens the workspace's Odoo in the browser, with debug set to "", "1", "assets" or "tests".
func (m *Manager) OpenOdoo(id, debug string) error {
	if !debugModes[debug] {
		return errors.New("unknown debug mode")
	}
	w, err := m.workspace(id)
	if err != nil {
		return err
	}
	s, err := m.settings()
	if err != nil {
		return err
	}
	return openURL(s, odooURL(m.odooPort(w), debug))
}

func openURL(s Settings, url string) error {
	op := s.Browser
	if op == "" {
		op = "xdg-open"
	}
	c := exec.Command(op, url)
	if err := c.Start(); err != nil {
		return err
	}
	go c.Wait()
	return nil
}
