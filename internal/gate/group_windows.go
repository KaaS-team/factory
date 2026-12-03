//go:build windows

package gate

import "os/exec"

// setGroup on Windows keeps exec's default cancellation, which kills the gate process only; Windows has
// no process groups to signal, so a child the gate script started can outlive a cancelled run.
func setGroup(*exec.Cmd) {}
