package pkginstaller

import (
	"testing"
)

func TestParseNixManifest(t *testing.T) {
	manifestArray := []byte(`{
		"version": 1,
		"elements": [
			{
				"attrPath": "packages.x86_64-linux.ripgrep",
				"storePaths": ["/nix/store/h123-ripgrep-14.1.0"]
			},
			{
				"storePaths": ["/nix/store/a456-neovim-0.10.0"]
			}
		]
	}`)

	pkgs := parseNixManifest(manifestArray)
	if len(pkgs) != 2 {
		t.Fatalf("expected 2 packages, got %d", len(pkgs))
	}
	if pkgs[0].Name != "ripgrep" {
		t.Errorf("expected first pkg 'ripgrep', got %q", pkgs[0].Name)
	}
	if pkgs[1].Name != "neovim" {
		t.Errorf("expected second pkg 'neovim', got %q", pkgs[1].Name)
	}

	manifestMap := []byte(`{
		"version": 1,
		"elements": {
			"git": {},
			"zsh": {}
		}
	}`)
	mapPkgs := parseNixManifest(manifestMap)
	if len(mapPkgs) != 2 {
		t.Fatalf("expected 2 packages from map manifest, got %d", len(mapPkgs))
	}
}

func TestNixInstallableGenerator(t *testing.T) {
	gen := nixInstallableGenerator()
	res := gen([]string{"nix", "shell", "nix"}, "nix shell ", "nix")
	if len(res) == 0 {
		t.Fatalf("expected suggestions for 'nix' prefix, got empty")
	}
	if res[0].Cmd != "nixpkgs#" {
		t.Errorf("expected first suggestion 'nixpkgs#', got %s", res[0].Cmd)
	}
}
