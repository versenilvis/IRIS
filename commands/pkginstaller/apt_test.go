package pkginstaller

import (
	"testing"
)

func TestParseDpkgStatus(t *testing.T) {
	sampleStatus := []byte(`Package: bash
Status: install ok installed
Priority: required
Section: shells
Installed-Size: 7300
Maintainer: Debian Bash Maintainers

Package: curl
Status: install ok installed
Priority: optional
Section: web

Package: old-pkg
Status: deinstall ok config-files
Priority: extra

Package: purged-pkg
Status: purge ok not-installed
Priority: extra
`)

	pkgs := parseDpkgStatus(sampleStatus)
	if len(pkgs) != 2 {
		t.Fatalf("expected 2 installed packages, got %d", len(pkgs))
	}
	if pkgs[0].Name != "bash" {
		t.Errorf("expected first pkg 'bash', got %q", pkgs[0].Name)
	}
	if pkgs[1].Name != "curl" {
		t.Errorf("expected second pkg 'curl', got %q", pkgs[1].Name)
	}
}

func TestAptInstallGeneratorFlag(t *testing.T) {
	gen := aptInstallGenerator()
	res := gen([]string{"apt", "install", "-y"}, "apt install ", "-y")
	if res != nil {
		t.Errorf("expected nil when typing flag partial, got %v", res)
	}
}
