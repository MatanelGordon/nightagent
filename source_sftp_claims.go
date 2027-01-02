// U2 owns this file: Begin, Claim and Finish of an SFTP source.

package main

import "context"

// Begin, Claim and Finish write nothing: a read-only source keeps its prompts
// where they are and marks nothing on the server, so no prompt is ever lost
// to another instance and none is removed after its run.
func (s *sftpSource) Begin(_ context.Context, start sourceStart) (sourceLease, error) {
	return sourceLease{Start: start}, nil
}

func (s *sftpSource) Claim(context.Context, sourceLease, []sourceEntry) ([]sourceEntry, error) {
	return nil, nil
}

func (s *sftpSource) Finish(context.Context, sourceLease, bool, []sourceEntry) []sourceLeft {
	return nil
}
