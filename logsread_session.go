package main

// The rows of a step's session for a range.

// logSessionSource reads the rows of one step log.
type logSessionSource struct {
	at   where
	sent string
}

func newLogSessionSource(path string, at where, q logQuery, after *logRef, stats *logReadStats) (*logSessionSource, error) {
	s := &logSessionSource{at: at}
	if after != nil {
		s.sent = after.String()
	}
	return s, nil
}

func (s *logSessionSource) key() logSourceKey {
	return logSourceKey{session: true, step: s.at.Step, run: s.at.Run}
}
func (s *logSessionSource) peek() (*logRow, error) { return nil, nil }
func (s *logSessionSource) pop()                   {}
func (s *logSessionSource) last() string           { return s.sent }
func (s *logSessionSource) close()                 {}
