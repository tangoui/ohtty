package i18n

import (
	"errors"
	"fmt"
	"testing"
)

func TestWrappedErrorPreservesCauseAndLocalizes(t *testing.T) {
	cause := errors.New("文档.txt {detail}")
	err := WrapError(cause, "settings.languageSaveFailed", "error", cause)
	if !errors.Is(err, cause) {
		t.Fatal("lost the underlying error")
	}
	if got := err.Error(); got != "保存语言设置失败 · 文档.txt {detail}" {
		t.Fatalf("original error: %q", got)
	}
	outer := fmt.Errorf("set preferences: %w", err)
	if got := ErrorText(English, outer); got != "set preferences: Could not save the language setting · 文档.txt {detail}" {
		t.Fatalf("translated error: %q", got)
	}
}
