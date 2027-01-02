package main

import (
	"encoding/base64"
	"encoding/hex"
	"net/url"
	"strconv"
	"strings"
)

// sftpHiddenText stands for a text of the server that could hold the password.
const sftpHiddenText = "the server's text is left out, because it could hold the password"

// sftpHiddenError is an error of a connection whose text does not repeat the
// password of its sign-in. What the error is (errors.Is and errors.As) stays.
type sftpHiddenError struct {
	text string
	err  error
}

func (e *sftpHiddenError) Error() string { return e.text }
func (e *sftpHiddenError) Unwrap() error { return e.err }

// sftpHide leaves out the text of an error that holds the password of the
// sign-in. The server gets the password when NightAgent signs in, and it words
// its own failures: a hostile or broken one can send the password back, and
// that text would reach the API, the health row and the log. The whole text
// goes, because a mask in the middle of it would show what the password is.
//
// It is called where the text of a server comes in (sftpOpen and the errors of
// a connection): before NightAgent puts its own words around it, which may be
// the same as a password, and before any cut, which could leave the start of
// one. The words of the SSH and SFTP libraries count as the server's.
func sftpHide(err error, password string) error {
	if err == nil || password == "" || !sftpHolds(err.Error(), password) {
		return err
	}
	return &sftpHiddenError{text: sftpHiddenText, err: err}
}

// sftpHolds says whether a text holds the password as it is or in one of the
// usual encodings, without regard to letter case and backslashes. The SFTP
// library quotes the texts of a server, which may hold a quoted password
// already, so the backslashes of any number of quotings are left out. A server
// can still send the password in a form that is not looked for here, such as
// reversed, cut in two or encoded together with other text.
func sftpHolds(text, password string) bool {
	folded := sftpFold(text)
	quoted := strconv.Quote(password)
	for _, form := range []string{
		password, quoted[1 : len(quoted)-1], url.QueryEscape(password), url.PathEscape(password),
		hex.EncodeToString([]byte(password)),
		base64.RawStdEncoding.EncodeToString([]byte(password)), base64.RawURLEncoding.EncodeToString([]byte(password)),
	} {
		look := sftpFold(form)
		if look == "" { // backslashes alone: every text holds an empty one
			if strings.Contains(text, form) {
				return true
			}
			continue
		}
		if strings.Contains(folded, look) {
			return true
		}
	}
	return false
}

// sftpFold makes texts that differ only in letter case or quoting the same.
func sftpFold(text string) string {
	return strings.ToLower(strings.ToUpper(strings.ReplaceAll(text, `\`, "")))
}
