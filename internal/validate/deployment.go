package validate

import (
	"github.com/IaCConsole/zonal-transformer/internal/kube"
)

// checkTargetDeployments interprets targeted Deployments as typed objects and
// runs semantic validation. Decode errors (wrong API version, malformed field
// types) are reported, never skipped.
func checkTargetDeployments(targets *targetSet, rep *Report) {
	for _, t := range targets.list {
		if t.Group() != "apps" || t.Version() != "v1" {
			rep.Unsupportedf(t.String(), "unsupported Deployment apiVersion %q: only apps/v1 is supported", t.APIVersion())
			continue
		}
		dep, err := kube.Deployment(t)
		if err != nil {
			rep.Errorf(t.String(), "%v", err)
			continue
		}
		for _, problem := range kube.ValidateDeployment(dep) {
			rep.Errorf(t.String(), "%v", problem)
		}
	}
}
