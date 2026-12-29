//go:build windows

package agent

// Orphan detection is not implemented on Windows: without a recorded start
// time StopOrphan never matches, and nothing is stopped.
func processStart(int) string { return "" }

func stopOrphanGroup(int, func() bool) {}
