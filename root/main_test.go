package root

import (
	"os"
	"testing"

	"github.com/versenilvis/iris/internal/scoring"
	"go.uber.org/goleak"
)

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "iris-root-test-*")
	if err != nil {
		panic(err)
	}
	if err = os.Setenv("XDG_DATA_HOME", dir); err != nil {
		panic(err)
	}
	if err = os.Setenv("HISTFILE", dir+"/history"); err != nil {
		panic(err)
	}
	code := m.Run()
	scoring.CloseGlobalFrecencyStore()
	_ = os.RemoveAll(dir)
	if code == 0 {
		if err := goleak.Find(); err != nil {
			_, _ = os.Stderr.WriteString("goleak: " + err.Error() + "\n")
			os.Exit(1)
		}
	}
	os.Exit(code)
}
