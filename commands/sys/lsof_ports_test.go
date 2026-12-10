package sys

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/versenilvis/iris/spec"
)

func TestFetchListeningPortsFromSS(t *testing.T) {
	binDir := t.TempDir()
	t.Setenv("PATH", binDir)
	ss := "#!/bin/sh\n[ \"$1\" = -ltnpH ] || exit 1\nprintf '%s\\n' 'LISTEN 0 128 127.0.0.1:38081 0.0.0.0:*'\n"
	if err := os.WriteFile(filepath.Join(binDir, "ss"), []byte(ss), 0o755); err != nil {
		t.Fatal(err)
	}
	portCacheMu.Lock()
	cachedPortList = nil
	portCacheMu.Unlock()
	t.Cleanup(func() {
		portCacheMu.Lock()
		cachedPortList = nil
		portCacheMu.Unlock()
	})

	ports := fetchListeningPorts()
	if len(ports) != 1 || ports[0].Cmd != ":38081" {
		t.Fatalf("expected port :38081 from ss, got %v", ports)
	}
}

func TestParseSSOutput(t *testing.T) {
	sample := `LISTEN 0 4096 127.0.0.1:39891 0.0.0.0:* users:(("agy",pid=4342,fd=13))
LISTEN 0 511 127.0.0.1:46541 0.0.0.0:* users:(("antigravity-ide",pid=4061,fd=89))
LISTEN 0 4096 127.0.0.54:53 0.0.0.0:*
LISTEN 0 4096 [::]:5355 [::]:* users:(("systemd-resolve",pid=900,fd=12))
`
	res := parseSSOutput([]byte(sample))
	if len(res) < 3 {
		t.Fatalf("expected at least 3 ports, got %d", len(res))
	}

	foundAgy := false
	foundIde := false
	for _, p := range res {
		if p.Cmd == ":39891" && p.Desc == "agy" {
			foundAgy = true
		}
		if p.Cmd == ":46541" && p.Desc == "antigravity-ide" {
			foundIde = true
		}
	}
	if !foundAgy || !foundIde {
		t.Errorf("missing parsed agy or antigravity-ide ports: %v", res)
	}
}

func TestParseLsofOutput(t *testing.T) {
	sample := `p4061
cantigravity-ide
n127.0.0.1:46541
p4342
cagy
n127.0.0.1:42291
n127.0.0.1:39891
`
	res := parseLsofOutput([]byte(sample))
	if len(res) < 3 {
		t.Fatalf("expected at least 3 ports, got %d", len(res))
	}

	foundIde := false
	foundAgy := false
	for _, p := range res {
		if p.Cmd == ":46541" && p.Desc == "antigravity-ide" {
			foundIde = true
		}
		if p.Cmd == ":42291" && p.Desc == "agy" {
			foundAgy = true
		}
	}
	if !foundIde || !foundAgy {
		t.Errorf("missing parsed lsof ports: %v", res)
	}
}

func TestLsofPortGenerator_Filter(t *testing.T) {
	portCacheMu.Lock()
	cachedPortList = []spec.Suggestion{
		{Cmd: ":8080", Desc: "node", Priority: 90},
		{Cmd: ":3000", Desc: "next-server", Priority: 90},
		{Cmd: ":5432", Desc: "postgres", Priority: 90},
	}
	portCacheTime = time.Now()
	portCacheMu.Unlock()

	// partial ":80" matches live :8080 as top suggestion
	res := LsofPortGenerator(nil, "lsof", ":80")
	if len(res) == 0 || res[0].Cmd != ":8080" || res[0].Desc != "node" {
		t.Errorf("expected :8080 node at top for partial :80, got %v", res)
	}

	// partial "3000" (without leading colon)
	res3 := LsofPortGenerator(nil, "lsof", "3000")
	if len(res3) == 0 || res3[0].Cmd != ":3000" || res3[0].Desc != "next-server" {
		t.Errorf("expected :3000 next-server for partial 3000, got %v", res3)
	}

	// partial "TCP:"
	resTCP := LsofPortGenerator(nil, "lsof", "TCP:")
	foundTCP := false
	for _, r := range resTCP {
		if strings.HasPrefix(r.Cmd, "TCP:") {
			foundTCP = true
			break
		}
	}
	if !foundTCP {
		t.Errorf("expected TCP: protocol suggestion for partial TCP:")
	}
}

func TestLookup_LsofAttachedAndSubshell(t *testing.T) {
	portCacheMu.Lock()
	cachedPortList = []spec.Suggestion{
		{Cmd: ":39891", Desc: "agy", Priority: 90},
		{Cmd: ":46541", Desc: "antigravity-ide", Priority: 90},
		{Cmd: ":8080", Desc: "node", Priority: 90},
	}
	portCacheTime = time.Now()
	portCacheMu.Unlock()

	t.Run("lsof -i: suggests attached live listening ports", func(t *testing.T) {
		res := spec.Lookup("lsof -i:")
		if len(res) == 0 {
			t.Fatalf("expected port suggestions for lsof -i:")
		}
		foundReal := false
		for _, r := range res {
			if strings.Contains(r.Cmd, "-i:39891") && r.Desc == "agy" {
				foundReal = true
				break
			}
		}
		if !foundReal {
			t.Errorf("missing live port :39891 in lsof -i: suggestions: %v", res)
		}
	})

	t.Run("kill -9 $(lsof -t -i:8 suggests live listening port :8080", func(t *testing.T) {
		res := spec.Lookup("kill -9 $(lsof -t -i:8")
		if len(res) == 0 || !strings.Contains(res[0].Cmd, "-i:8080") || res[0].Desc != "node" {
			t.Fatalf("expected live port :8080 node at top for partial :8, got: %v", res)
		}
	})

	t.Run("non-existent port returns no fake suggestions", func(t *testing.T) {
		res := spec.Lookup("kill -9 $(lsof -t -i:9999")
		if len(res) > 0 {
			t.Errorf("expected 0 suggestions for non-existent port 9999, got: %v", res)
		}
	})

	t.Run("kill -9 $(lsof - suggests options", func(t *testing.T) {
		resNoParen := spec.Lookup("kill -9 $(lsof -")
		if len(resNoParen) == 0 {
			t.Fatalf("expected options for kill -9 $(lsof -")
		}
	})
}
