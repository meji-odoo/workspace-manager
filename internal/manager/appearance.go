package manager

import (
	"bytes"
	"encoding/base64"
	"errors"
	"image"
	_ "image/jpeg" // decode pictures to check them
	_ "image/png"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// backgrounds are the patterns drawn behind the window ("photo" is your own picture).
var backgrounds = map[string]bool{"none": true, "code": true, "graph": true, "rings": true, "dots": true, "photo": true}

var hexColour = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

// maxPicture bounds the background picture. The window shrinks it to 1920 pixels before sending it.
const maxPicture = 8 << 20

func cleanAppearance(s *Settings) error {
	s.Accent = strings.ToLower(strings.TrimSpace(s.Accent))
	if s.Accent != "" && !hexColour.MatchString(s.Accent) {
		return errors.New("the colour must look like #1d4f91")
	}
	if s.Background == "" {
		s.Background = "none"
	}
	if !backgrounds[s.Background] {
		return errors.New("unknown background")
	}
	if s.BackgroundStrength == 0 {
		s.BackgroundStrength = 12
	}
	s.BackgroundStrength = min(max(s.BackgroundStrength, 5), 40)
	return nil
}

func (m *Manager) picturePath() string { return filepath.Join(m.dir, "background.jpg") }

// SaveBackground keeps a picture (a data: URL of a JPEG or PNG) as the background picture.
func (m *Manager) SaveBackground(dataURL string) error {
	header, payload, found := strings.Cut(dataURL, ",")
	if !found || (header != "data:image/jpeg;base64" && header != "data:image/png;base64") {
		return errors.New("expected a JPEG or PNG picture")
	}
	if base64.StdEncoding.DecodedLen(len(payload)) > maxPicture {
		return errors.New("the picture is larger than 8 MB")
	}
	data, err := base64.StdEncoding.DecodeString(payload)
	if err != nil {
		return errors.New("the picture could not be read")
	}
	if _, _, err = image.DecodeConfig(bytes.NewReader(data)); err != nil {
		return errors.New("the file is not a picture")
	}
	tmp := m.picturePath() + ".tmp"
	if err = os.WriteFile(tmp, data, 0600); err != nil {
		return err
	}
	return os.Rename(tmp, m.picturePath())
}

// Background returns the background picture as a data: URL, or "" when there is none.
func (m *Manager) Background() (string, error) {
	data, err := os.ReadFile(m.picturePath())
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	kind := "image/jpeg"
	if bytes.HasPrefix(data, []byte("\x89PNG")) {
		kind = "image/png"
	}
	return "data:" + kind + ";base64," + base64.StdEncoding.EncodeToString(data), nil
}
