package window

import (
	"os"
	"testing"

	"github.com/tangoui/ohtty/internal/core/i18n"
)

func TestMain(m *testing.M) {
	i18n.SetCurrent(i18n.Chinese)
	os.Exit(m.Run())
}
