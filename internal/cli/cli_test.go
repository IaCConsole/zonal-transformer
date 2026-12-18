package cli

import (
	"bytes"
	"strings"
	"testing"
)

func run(t *testing.T, args []string, stdin string) (code int, stdout, stderr string) {
	t.Helper()
	var out, errOut bytes.Buffer
	code = Run(args, strings.NewReader(stdin), &out, &errOut)
	return code, out.String(), errOut.String()
}

func TestVersion(t *testing.T) {
	code, stdout, stderr := run(t, []string{"--version"}, "")
	if code != ExitOK {
		t.Fatalf("exit code = %d, want %d (stderr: %s)", code, ExitOK, stderr)
	}
	if !strings.Contains(stdout, "zonal-transformer") {
		t.Fatalf("stdout = %q, want version line", stdout)
	}
}

func TestNormalizesStdin(t *testing.T) {
	in := "---\napiVersion: v1\nkind: Namespace\nmetadata:\n  name: payments\n"
	code, stdout, stderr := run(t, nil, in)
	if code != ExitOK {
		t.Fatalf("exit code = %d, want %d (stderr: %s)", code, ExitOK, stderr)
	}
	if !strings.Contains(stdout, "name: payments") {
		t.Fatalf("stdout = %q, want normalized manifest", stdout)
	}
}

func TestInvalidYAMLFailsClosed(t *testing.T) {
	code, stdout, stderr := run(t, nil, "kind: [unclosed\n")
	if code != ExitInvalid {
		t.Fatalf("exit code = %d, want %d", code, ExitInvalid)
	}
	if stdout != "" {
		t.Fatalf("stdout = %q, want empty on error", stdout)
	}
	if !strings.Contains(stderr, "error:") {
		t.Fatalf("stderr = %q, want diagnostic", stderr)
	}
}

func TestUnexpectedArguments(t *testing.T) {
	code, _, _ := run(t, []string{"extra"}, "")
	if code != ExitInvalid {
		t.Fatalf("exit code = %d, want %d", code, ExitInvalid)
	}
}
