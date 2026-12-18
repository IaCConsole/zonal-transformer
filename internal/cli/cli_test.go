package cli

import (
	"bytes"
	"os"
	"path/filepath"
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

const testPolicy = `apiVersion: zonal-transformer.io/v1alpha1
kind: ZonalPolicy
metadata:
  name: payments
spec:
  enabled: true
  strategy: PerZone
  zones: [eu-west-1a, eu-west-1b]
  targets:
    - kind: Deployment
      namespace: payments
      name: payments
  replicas:
    mode: perZone
    minPerZone: 2
    maxPerZone: 4
`

const testDeployment = `apiVersion: apps/v1
kind: Deployment
metadata:
  name: payments
  namespace: payments
spec:
  replicas: 2
  selector:
    matchLabels:
      app: payments
  template:
    metadata:
      labels:
        app: payments
    spec:
      containers:
        - name: api
          image: example/api:1
          readinessProbe:
            httpGet:
              path: /ready
              port: 8080
`

const testStatefulSet = `apiVersion: apps/v1
kind: StatefulSet
metadata:
  name: payments
  namespace: payments
spec:
  serviceName: payments
  selector:
    matchLabels:
      app: payments
  template:
    metadata:
      labels:
        app: payments
    spec:
      containers:
        - name: api
          image: example/api:1
`

func writePolicy(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "policy.yaml")
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write policy: %v", err)
	}
	return path
}

func TestTransformWithPolicy(t *testing.T) {
	path := writePolicy(t, testPolicy)
	code, stdout, stderr := run(t, []string{"--policy", path}, testDeployment)
	if code != ExitOK {
		t.Fatalf("exit code = %d, want %d (stderr: %s)", code, ExitOK, stderr)
	}
	for _, want := range []string{"payments-eu-west-1a", "payments-eu-west-1b"} {
		if !strings.Contains(stdout, want) {
			t.Fatalf("stdout missing %q:\n%s", want, stdout)
		}
	}
	for _, want := range []string{"Generated (2):", "Preserved (1):", "PASS: 0 errors"} {
		if !strings.Contains(stderr, want) {
			t.Fatalf("report missing %q:\n%s", want, stderr)
		}
	}
}

func TestDryRunWritesNoManifests(t *testing.T) {
	path := writePolicy(t, testPolicy)
	code, stdout, stderr := run(t, []string{"--policy", path, "--dry-run"}, testDeployment)
	if code != ExitOK {
		t.Fatalf("exit code = %d, want %d (stderr: %s)", code, ExitOK, stderr)
	}
	if stdout != "" {
		t.Fatalf("stdout = %q, want empty in dry-run", stdout)
	}
	if !strings.Contains(stderr, "Mode: dry-run") || !strings.Contains(stderr, "Generated (2):") {
		t.Fatalf("unexpected report:\n%s", stderr)
	}
}

func TestStrictTreatsWarningsAsErrors(t *testing.T) {
	path := writePolicy(t, testPolicy)
	single := strings.Replace(testDeployment, "replicas: 2", "replicas: 1", 1)
	code, stdout, stderr := run(t, []string{"--policy", path, "--strict"}, single)
	if code != ExitInvalid {
		t.Fatalf("exit code = %d, want %d", code, ExitInvalid)
	}
	if stdout != "" {
		t.Fatalf("stdout = %q, want empty in strict failure", stdout)
	}
	if !strings.Contains(stderr, "single replica") {
		t.Fatalf("stderr missing the warning:\n%s", stderr)
	}
}

func TestUnsupportedResourceExitCode(t *testing.T) {
	pol := strings.Replace(testPolicy, "    - kind: Deployment", "    - kind: StatefulSet", 1)
	path := writePolicy(t, pol)
	code, stdout, stderr := run(t, []string{"--policy", path}, testStatefulSet)
	if code != ExitUnsupported {
		t.Fatalf("exit code = %d, want %d", code, ExitUnsupported)
	}
	if stdout != "" {
		t.Fatalf("stdout = %q, want empty", stdout)
	}
	if !strings.Contains(stderr, "unsupported target kind") {
		t.Fatalf("stderr = %q, want unsupported diagnostic", stderr)
	}
}

func TestValidationErrorExitCode(t *testing.T) {
	pol := strings.Replace(testPolicy, "      name: payments", "      name: missing", 1)
	path := writePolicy(t, pol)
	code, stdout, stderr := run(t, []string{"--policy", path}, testDeployment)
	if code != ExitInvalid {
		t.Fatalf("exit code = %d, want %d", code, ExitInvalid)
	}
	if stdout != "" {
		t.Fatalf("stdout = %q, want empty", stdout)
	}
	if !strings.Contains(stderr, "target not found") {
		t.Fatalf("stderr = %q, want target diagnostic", stderr)
	}
}

func TestInvalidPolicyExitCode(t *testing.T) {
	pol := strings.Replace(testPolicy, "  replicas:", "  mystery: true\n  replicas:", 1)
	path := writePolicy(t, pol)
	code, stdout, stderr := run(t, []string{"--policy", path}, testDeployment)
	if code != ExitInvalid {
		t.Fatalf("exit code = %d, want %d", code, ExitInvalid)
	}
	if stdout != "" {
		t.Fatalf("stdout = %q, want empty", stdout)
	}
	if !strings.Contains(stderr, "mystery") {
		t.Fatalf("stderr = %q, want unknown field diagnostic", stderr)
	}
}

func TestDisabledPolicyPassesThrough(t *testing.T) {
	pol := strings.Replace(testPolicy, "enabled: true", "enabled: false", 1)
	path := writePolicy(t, pol)
	code, stdout, stderr := run(t, []string{"--policy", path}, testDeployment)
	if code != ExitOK {
		t.Fatalf("exit code = %d, want %d (stderr: %s)", code, ExitOK, stderr)
	}
	if !strings.Contains(stdout, "name: payments") {
		t.Fatalf("stdout = %q, want the original workload", stdout)
	}
	if !strings.Contains(stderr, "Generated (0):") {
		t.Fatalf("report should show no generated resources:\n%s", stderr)
	}
}

func TestZonalModeIsIdempotent(t *testing.T) {
	pol := strings.Replace(testPolicy, "  replicas:", "  availability:\n    migrationMode: zonal\n  replicas:", 1)
	path := writePolicy(t, pol)

	code, first, stderr := run(t, []string{"--policy", path}, testDeployment)
	if code != ExitOK {
		t.Fatalf("first run exit code = %d (stderr: %s)", code, stderr)
	}
	code, second, stderr := run(t, []string{"--policy", path, "--strict"}, first)
	if code != ExitOK {
		t.Fatalf("second run exit code = %d, want %d (stderr: %s)", code, ExitOK, stderr)
	}
	if second != first {
		t.Fatalf("second run changed the stream\n--- first ---\n%s\n--- second ---\n%s", first, second)
	}
}

func TestPolicyRequiredForDryRun(t *testing.T) {
	code, _, stderr := run(t, []string{"--dry-run"}, testDeployment)
	if code != ExitInvalid {
		t.Fatalf("exit code = %d, want %d", code, ExitInvalid)
	}
	if !strings.Contains(stderr, "--policy is required") {
		t.Fatalf("stderr = %q, want a policy requirement", stderr)
	}
}

func TestRecreateStrategyIsRejected(t *testing.T) {
	path := writePolicy(t, testPolicy)
	recreate := strings.Replace(testDeployment, "spec:\n  replicas: 2", "spec:\n  replicas: 2\n  strategy:\n    type: Recreate", 1)
	code, stdout, stderr := run(t, []string{"--policy", path}, recreate)
	if code != ExitInvalid {
		t.Fatalf("exit code = %d, want %d", code, ExitInvalid)
	}
	if stdout != "" {
		t.Fatalf("stdout = %q, want empty", stdout)
	}
	if !strings.Contains(stderr, "Recreate") {
		t.Fatalf("stderr = %q, want Recreate diagnostic", stderr)
	}
}
