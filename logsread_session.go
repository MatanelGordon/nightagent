package main

// The rows of a step's session for a range.

// logReadSession reads the rows of one step log.
type logReadSession struct {
	at   where
	sent string
}

func logReadSessionOpen(path string, at where, q logQuery, after *logRef, stats *logReadStats) (*logReadSession, error) {
	s := &logReadSession{at: at}
	if after != nil {
		s.sent = after.String()
	}
	return s, nil
}

func (s *logReadSession) key() logReadKey {
	return logReadKey{session: true, step: s.at.Step, run: s.at.Run}
}
func (s *logReadSession) peek() (*logRow, error) { return nil, nil }
func (s *logReadSession) pop()                   {}
func (s *logReadSession) last() string           { return s.sent }
func (s *logReadSession) close()                 {}
