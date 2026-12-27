package activities

import "github.com/vishu42/openplan/internal/runner"

// SetTerraformExecutor makes the bodies run tofu through executor.
//
// tofu is a boundary openplan does not own, and NewBodies wires the real
// subprocess executor with no exported option, so the external tests reach
// the subprocess seam through this one test-only hook, and the rest of the
// run-terraform body runs as it does in a sandbox.
func SetTerraformExecutor(bodies *Bodies, executor runner.CommandExecutor) {
	bodies.terraform = runner.NewLocalTerraformRunnerWithExecutor(executor)
}
