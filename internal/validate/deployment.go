package validate

import (
	"github.com/IaCConsole/zonal-transformer/internal/kube"
)

// checkTargetDeployments interprets targeted Deployments as typed objects and
// runs semantic validation. Decode errors (wrong API version, malformed field
// types) are reported, never skipped.
func checkTargetDeployments(targets *targetSet, rep *Report) {
	for _, t := range targets.list {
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
