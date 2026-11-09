//go:build !linux

package resources

import "fmt"

const maxPrimusBenchReportBytes = 64 * 1024

func readPrimusBenchReportAnchored(_ string, _ []string) ([]byte, error) {
	return nil, fmt.Errorf("anchored PrimusBench report reads require Linux")
}
