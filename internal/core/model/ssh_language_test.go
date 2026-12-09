package model

import (
	"testing"

	"github.com/tangoui/ohtty/internal/core/i18n"
)

func TestSSHHostValidationLanguage(t *testing.T) {
	err := (SSHHost{}).Validate()
	if err == nil || err.Error() != "请输入主机名称" {
		t.Fatalf("legacy validation error: %v", err)
	}
	if got := i18n.ErrorText(i18n.English, err); got != "Enter a host name." {
		t.Fatalf("English validation error: %q", got)
	}
}
