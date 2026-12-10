package spec_test

import (
	"bytes"
	"strings"
	"testing"

	"github.com/versenilvis/iris/spec"
	"mvdan.cc/sh/v3/syntax"
)

func printNode(node syntax.Node) string {
	var buf bytes.Buffer
	_ = syntax.NewPrinter().Print(&buf, node)
	return buf.String()
}

func unquotedWord(w *syntax.Word) string {
	if w == nil {
		return ""
	}
	var sb strings.Builder
	for _, p := range w.Parts {
		switch part := p.(type) {
		case *syntax.Lit:
			sb.WriteString(part.Value)
		case *syntax.SglQuoted:
			sb.WriteString(part.Value)
		case *syntax.DblQuoted:
			for _, dp := range part.Parts {
				switch dpart := dp.(type) {
				case *syntax.Lit:
					sb.WriteString(dpart.Value)
				default:
					sb.WriteString(printNode(dpart))
				}
			}
		default:
			sb.WriteString(printNode(part))
		}
	}
	return sb.String()
}

func rightmostStmtCall(stmt *syntax.Stmt) *syntax.CallExpr {
	if stmt == nil {
		return nil
	}
	switch cmd := stmt.Cmd.(type) {
	case *syntax.CallExpr:
		return cmd
	case *syntax.BinaryCmd:
		return rightmostStmtCall(cmd.Y)
	default:
		return nil
	}
}

func TestOracleCompleteCommands(t *testing.T) {
	cases := []string{
		"git status",
		"git commit -m initial",
		"git checkout -b feature/test",
		"docker run -d -p 8080:80 nginx",
		"docker build -t app:latest .",
		"ls -la /var/log",
		"echo hello world",
		`echo "hello world"`,
		`echo 'single quoted'`,
		"grep -rn pattern ./src",
		"cargo build --release",
		"npm install --save-dev typescript",
		"go test ./...",
		"find . -name *.go -type f",
		"tar -czvf archive.tar.gz file1 file2",
		"curl -s https://api.example.com",
		"kill -9 $(lsof -t -i:8081)",
		"cat file.txt | grep error",
		"ps aux | grep node | awk pattern",
		"git add . && git commit -m done",
		"mkdir -p build || exit 1",
		"FOO=bar cmd arg1 arg2",
		"A=1 B=2 node app.js",
		"cat input.txt | A=1 grep test",
		"test -f file && B=2 rm file",
		"ssh -p 22 user@host",
		"python3 -m venv .venv",
		"systemctl restart nginx",
		"kubectl get pods -n kube-system",
		"chmod 755 script.sh",
		"cp -r src/ /backup/",
		"head -n 20 access.log",
		"tail -f /var/log/syslog",
		"wc -l file.txt",
	}

	parser := syntax.NewParser()

	for _, input := range cases {
		t.Run(input, func(t *testing.T) {
			file, err := parser.Parse(strings.NewReader(input), "")
			if err != nil {
				t.Fatalf("oracle failed to parse %q: %v", input, err)
			}

			if len(file.Stmts) == 0 {
				t.Fatalf("oracle found no statements for %q", input)
			}

			oracleCall := rightmostStmtCall(file.Stmts[len(file.Stmts)-1])
			if oracleCall == nil || len(oracleCall.Args) == 0 {
				t.Fatalf("oracle found no call for %q", input)
			}

			wantCmd := unquotedWord(oracleCall.Args[0])
			var wantArgs []string
			for _, arg := range oracleCall.Args[1:] {
				wantArgs = append(wantArgs, unquotedWord(arg))
			}

			got := spec.ParseContext(input, -1)

			if got.Command != wantCmd {
				t.Errorf("command mismatch for %q: got %q, oracle want %q", input, got.Command, wantCmd)
			}

			if len(got.Args) != len(wantArgs) {
				t.Errorf("args count mismatch for %q: got %d (%v), oracle want %d (%v)",
					input, len(got.Args), got.Args, len(wantArgs), wantArgs)
			} else {
				for i := range got.Args {
					if got.Args[i] != wantArgs[i] {
						t.Errorf("arg[%d] mismatch for %q: got %q, oracle want %q",
							i, input, got.Args[i], wantArgs[i])
					}
				}
			}
		})
	}
}

func TestOracleTokenize(t *testing.T) {
	cases := []string{
		"git status",
		"git commit -m initial",
		"docker run -d -p 8080:80 nginx",
		"echo hello world",
		`echo "hello world"`,
		`echo 'single quoted'`,
		"grep -rn pattern ./src",
		"cargo build --release",
		"tar -czvf archive.tar.gz file1 file2",
		"curl -s https://api.example.com",
		"kill -9 $(lsof -t -i:8081)",
		"FOO=bar cmd arg1 arg2",
		"ssh -p 22 user@host",
	}

	parser := syntax.NewParser()

	for _, input := range cases {
		t.Run(input, func(t *testing.T) {
			var wantTokens []string
			for word, err := range parser.WordsSeq(strings.NewReader(input)) {
				if err != nil {
					t.Fatalf("oracle words failed on %q: %v", input, err)
				}
				wantTokens = append(wantTokens, unquotedWord(word))
			}

			gotTokens := spec.Tokenize(input)

			if len(gotTokens) != len(wantTokens) {
				t.Fatalf("tokenize length mismatch for %q: got %d (%v), want %d (%v)",
					input, len(gotTokens), gotTokens, len(wantTokens), wantTokens)
			}

			for i := range gotTokens {
				if gotTokens[i] != wantTokens[i] {
					t.Errorf("token[%d] mismatch for %q: got %q, want %q",
						i, input, gotTokens[i], wantTokens[i])
				}
			}
		})
	}
}
