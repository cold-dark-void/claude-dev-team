package chief

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// MUST/CDT-885 AC9: product Go source and the resume prompt carry no
// model-specific tool or markup names. This test is the only CDT-885 proof
// that spells those names; pinned recordings and other tests are excluded.
func TestCDT885GuardRejectsModelSpecificStrings(t *testing.T) {
	banned := []string{"dsml", "run_command", "run_terminal_command"}
	err := filepath.Walk("..", func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() {
			if info.Name() == "testdata" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		lower := strings.ToLower(string(raw))
		for _, token := range banned {
			if strings.Contains(lower, token) {
				t.Errorf("%s contains prohibited token %q", path, token)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	prompt := strings.ToLower(continuePrompt(nil, "CDT-885", "CDT-885", ""))
	for _, token := range banned {
		if strings.Contains(prompt, token) {
			t.Errorf("continue prompt contains prohibited token %q", token)
		}
	}
}
