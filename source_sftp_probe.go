// U4 owns this file: the write checks of an SFTP source.

package main

import "context"

// checkWriting adds the checks of the write side to a health that is good so
// far. It checks nothing yet.
func (s *sftpSource) checkWriting(context.Context, *sourceHealth) {}
