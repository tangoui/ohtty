package main

import (
	"os"
	"runtime"
	"testing"
)

func TestCheckArchAcceptsOnlyTheNamedThinBuild(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("needs a Mach-O executable")
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	other := map[string]string{"arm64": "amd64", "amd64": "arm64"}[runtime.GOARCH]
	if err := checkArch(self, runtime.GOARCH); err != nil {
		t.Fatalf("own architecture rejected: %v", err)
	}
	if err := checkArch(self, other); err == nil {
		t.Fatalf("%s build accepted as %s", runtime.GOARCH, other)
	}
	if err := checkArch(self, "universal"); err == nil {
		t.Fatal("unknown architecture accepted")
	}
}
