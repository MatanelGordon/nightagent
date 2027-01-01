package main

import "strings"

// sftpHiddenError is an error of a connection whose text does not repeat the
// password of its sign-in. What the error is (errors.Is and errors.As) stays.
type sftpHiddenError struct {
	text string
	err  error
}

func (e *sftpHiddenError) Error() string { return e.text }
func (e *sftpHiddenError) Unwrap() error { return e.err }

// sftpHide takes the password of a sign-in out of the text of an error. The
// server gets the password when NightAgent signs in, and it words its own
// failures: a hostile or broken one can send the password back, and that text
// would reach the API, the health row and the log. It is done where the text
// of a server comes in (sftpOpen and the errors of a connection), before any
// cut, so that no start of a password is left by a cut.
func sftpHide(err error, password string) error {
	if err == nil || password == "" || !strings.Contains(err.Error(), password) {
		return err
	}
	return &sftpHiddenError{text: strings.ReplaceAll(err.Error(), password, hidden), err: err}
}
