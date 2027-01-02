// U3 owns this file: the settings of the write side of an SFTP source.

package main

import (
	"fmt"
	"path"
	"strings"
)

// sftpWriteOf checks the fields of the write side.
func sftpWriteOf(config sourceConfig) (outputs, claimMode string, err error) {
	id := config.ID
	if claimMode = fieldText(config.Fields["claim_mode"]); claimMode == "" {
		claimMode = sftpClaimAuto
	}
	if claimMode != sftpClaimAuto && claimMode != sftpClaimAtomic {
		return "", "", fmt.Errorf("sources.%s.claim_mode must be auto or atomic", id)
	}
	folder := fieldText(config.Fields["path"])
	outputs = fieldText(config.Fields["outputs"])
	switch {
	case outputs == "":
	case config.ReadOnly:
		return "", "", fmt.Errorf("sources.%s.outputs must be empty while read_only is true: a read-only SFTP source writes nothing to the server", id)
	case !path.IsAbs(outputs) || path.Clean(outputs) != outputs || strings.Contains(outputs, "\\") || sftpHasControl(outputs):
		return "", "", fmt.Errorf("sources.%s.outputs must be an absolute folder without . or .. parts or a slash at the end", id)
	case sftpInside(folder, outputs) || sftpInside(outputs, folder):
		return "", "", fmt.Errorf("sources.%s.outputs must be separate from sources.%s.path", id, id)
	}
	return outputs, claimMode, nil
}

// sftpInside says whether inner is outer or below it. Both are clean.
func sftpInside(outer, inner string) bool {
	return inner == outer || strings.HasPrefix(inner, strings.TrimSuffix(outer, "/")+"/")
}
