package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"net/http"
	"regexp"
	"strings"
	"syscall"
	"time"
)

// The names of the checks of a source, in the order they run. A check that
// cannot run because an earlier one failed is left out.
const (
	checkReach   = "reach"
	checkSignIn  = "sign_in"
	checkList    = "list"
	checkWrite   = "write"
	checkOutputs = "outputs"
)

// probeCleanup is how long a check may take to delete its test file, also when
// its own time is over.
const probeCleanup = 5 * time.Second

const outputsNotTested = "Copying answers was not tested, because nothing is written while testing a read-only source."

// add appends a check that began at started. A detail makes it a failed one.
func (h *sourceHealth) add(name, problem string, started time.Time) bool {
	h.Checks = append(h.Checks, sourceCheck{Name: name, OK: problem == "", Detail: problem, LatencyMS: time.Since(started).Milliseconds()})
	h.OK = problem == "" && (h.OK || len(h.Checks) == 1)
	return problem == ""
}

func (s *s3Source) Check(ctx context.Context) sourceHealth {
	var health sourceHealth
	if s.client.endpoint.Scheme == "http" && !localS3Host(s.client.endpoint.Hostname()) {
		health.Warnings = append(health.Warnings, "Plain HTTP sends the key and the prompts without encryption.")
	}
	if !s.checkReading(ctx, &health) {
		return health
	}
	if s.config.ReadOnly {
		if s.publishes() {
			health.Warnings = append(health.Warnings, outputsNotTested)
		}
		return health
	}
	started := time.Now()
	unconditional, err := s.probe(ctx, s.root+".nightagent/probe/", true)
	written := health.add(checkWrite, s.writeProblem(err), started)
	if written && unconditional {
		health.Warnings = append(health.Warnings, "This storage has no conditional writes, so use it with one NightAgent only.")
	}
	if s.publishes() {
		started = time.Now()
		_, err = s.probe(ctx, s.output, false)
		health.add(checkOutputs, s.writeProblem(err), started)
	}
	return health
}

func (s *s3Source) publishes() bool { return fieldText(s.config.Fields["outputs"]) != "" }

// checkReading adds reach, sign_in and list. One listing answers all three.
func (s *s3Source) checkReading(ctx context.Context, health *sourceHealth) bool {
	started := time.Now()
	objects, _, err := s.client.listDetailedMax(ctx, s.inbox, "/", 1)
	failed, problem := "", ""
	if err != nil {
		failed, problem = s.explain(err)
	}
	for _, name := range []string{checkReach, checkSignIn} {
		if failed == name {
			return health.add(name, problem, started)
		}
		health.add(name, "", started)
	}
	if problem == "" && len(objects) > 0 {
		_, err = s.client.Head(ctx, objects[0].Key)
		switch s3Status(err) {
		case http.StatusNotFound: // it went after the listing
		case http.StatusUnauthorized, http.StatusForbidden:
			problem = "This key may list the prompts, but not read them."
		default:
			if err != nil {
				_, problem = s.explain(err)
			}
		}
	}
	return health.add(checkList, problem, started)
}

// probeLeftError says that a test file was written and could not be deleted.
type probeLeftError struct {
	path string
	err  error
}

func (e *probeLeftError) Error() string {
	return "the test file " + e.path + " could not be deleted: " + e.err.Error()
}
func (e *probeLeftError) Unwrap() error { return e.err }

// probe writes a new object below prefix and deletes it. Its random name and
// the condition keep it from replacing anything, and it is only deleted when
// this probe wrote it. With twice it is written again: a storage that allows
// that ignores the condition, and unconditional is true.
func (s *s3Source) probe(ctx context.Context, prefix string, twice bool) (unconditional bool, err error) {
	token, err := randomSourceID()
	if err != nil {
		return false, err
	}
	key := prefix + ".nightagent-check-" + token
	body := []byte("NightAgent tests this source: " + token + "\n")
	options := s3PutOptions{IfNoneMatch: true, ContentType: "text/plain; charset=utf-8"}
	created, err := s.client.Put(ctx, key, body, options)
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), probeCleanup)
	defer cancel()
	if err != nil {
		// Without a clear refusal the object may be there: the reply can be lost.
		status := s3Status(err)
		if status >= 400 && status < 500 && status != http.StatusPreconditionFailed {
			return false, err
		}
		found, object, getErr := s.client.Get(cleanup, key, int64(len(body)))
		if getErr != nil || !bytes.Equal(found, body) {
			return false, err
		}
		created = object
		if status == http.StatusPreconditionFailed {
			err = nil // the first try did write it
		}
	}
	if err == nil && twice {
		again, secondErr := s.client.Put(ctx, key, body, options)
		switch {
		case secondErr == nil:
			unconditional, created = true, again
		case s3Status(secondErr) != http.StatusPreconditionFailed:
			err = secondErr
		}
	}
	deleteErr := s.client.Delete(cleanup, key, created.ETag)
	if err == nil && deleteErr != nil && s3Status(deleteErr) != http.StatusNotFound {
		err = &probeLeftError{path: key, err: deleteErr}
	}
	return unconditional, err
}

// writeProblem is a sentence about a probe that failed, or "".
func (s *s3Source) writeProblem(err error) string {
	if err == nil {
		return ""
	}
	action := "write"
	left := (*probeLeftError)(nil)
	if errors.As(err, &left) {
		action = "delete"
	}
	check, problem := s.explain(err)
	if check == checkList && s3Status(err) == http.StatusForbidden {
		problem = fmt.Sprintf("This key may not %s objects here%s.", action, s3CodeNote(err))
	}
	if left != nil {
		problem += " The test file " + left.path + " is still there."
	}
	return problem
}

// s3KeyProblems are the refusals that are about the key, by the code of the answer.
var s3KeyProblems = map[string]string{
	"InvalidAccessKeyId":           "The server does not know this access key ID.",
	"SignatureDoesNotMatch":        "The secret access key does not fit the access key ID. If the key is right, check the region and the endpoint.",
	"AuthorizationHeaderMalformed": "The server does not accept the signature. Check the region.",
	"ExpiredToken":                 "The session token has expired.",
	"TokenRefreshRequired":         "The session token has expired.",
	"InvalidToken":                 "The session token is not valid.",
	"RequestTimeTooSkewed":         "The clock of this machine differs too much from the clock of the server, so the key is refused.",
	"RequestExpired":               "The clock of this machine differs too much from the clock of the server, so the key is refused.",
	"InvalidSecurity":              "The server refuses this key.",
	"NotSignedUp":                  "The account of this key cannot use the storage.",
	"AccountProblem":               "The account of this key cannot use the storage.",
	"MissingSecurityHeader":        "The server refuses this key.",
	"MissingAuthenticationToken":   "The server asks for a key.",
	"Unauthorized":                 "The server refuses this key.",
}

var (
	s3CodePattern   = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9.]{0,63}$`)
	s3RegionPattern = regexp.MustCompile(`^[a-z0-9-]{1,40}$`)
)

// s3CodeNote is the code of a refusal in parentheses, or its status. The
// message of the server is never shown, since it can repeat what was sent.
func s3CodeNote(err error) string {
	var refused *s3Error
	if !errors.As(err, &refused) {
		return ""
	}
	if s3CodePattern.MatchString(refused.Code) {
		return " (" + refused.Code + ")"
	}
	return fmt.Sprintf(" (HTTP %d)", refused.Status)
}

// explain says which check an error of the storage belongs to, and what is
// wrong in a plain sentence without anything secret.
func (s *s3Source) explain(err error) (check, problem string) {
	bucket := s.client.bucket
	if errors.Is(err, errS3LongList) {
		return checkList, "The inbox holds too many objects to list."
	}
	var refused *s3Error
	if !errors.As(err, &refused) {
		return checkReach, s.explainTransport(err)
	}
	if problem, ok := s3KeyProblems[refused.Code]; ok {
		if refused.Code == "AuthorizationHeaderMalformed" && s3RegionPattern.MatchString(refused.Region) {
			problem = "The region is wrong. Set it to " + refused.Region + "."
		}
		return checkSignIn, problem
	}
	switch {
	case refused.Code == "" && refused.Status >= 400 && refused.Status < 500 && refused.Status != http.StatusUnauthorized && refused.Status != http.StatusForbidden:
		return checkReach, s.notStorage() // an S3 storage always names a code
	case refused.Status == http.StatusUnauthorized:
		return checkSignIn, "The server refuses this key" + s3CodeNote(err) + "."
	case refused.Status >= 500:
		return checkReach, fmt.Sprintf("%s answered that it cannot work now%s.", s.host(), s3CodeNote(err))
	case refused.Status == http.StatusForbidden:
		return checkList, fmt.Sprintf("Access to the bucket %s is denied%s.", bucket, s3CodeNote(err))
	case refused.Status >= 300 && refused.Status < 400 && s3RegionPattern.MatchString(refused.Region):
		return checkList, fmt.Sprintf("The bucket %s is in another region. Set the region to %s.", bucket, refused.Region)
	case refused.Status >= 300 && refused.Status < 400:
		return checkList, fmt.Sprintf("The bucket %s is at another address. Check the endpoint and the region.", bucket)
	case refused.Status == http.StatusNotFound:
		return checkList, fmt.Sprintf("The bucket %s does not exist at this endpoint.", bucket)
	}
	return checkList, fmt.Sprintf("%s refused the request%s.", s.host(), s3CodeNote(err))
}

// host is where the requests go, which includes the bucket for virtual hosting.
func (s *s3Source) host() string {
	if s.client.virtualHosted() {
		return s.client.bucket + "." + s.client.endpoint.Host
	}
	return s.client.endpoint.Host
}

// explainTransport is for a request that got no answer of an S3 storage.
func (s *s3Source) explainTransport(err error) string {
	host := s.host()
	var (
		dns       *net.DNSError
		network   net.Error
		authority x509.UnknownAuthorityError
		hostname  x509.HostnameError
		invalid   x509.CertificateInvalidError
		verify    *tls.CertificateVerificationError
		record    tls.RecordHeaderError
		request   *net.OpError
	)
	switch {
	case errors.Is(err, context.Canceled):
		return "The test was stopped before " + host + " answered."
	case errors.As(err, &dns) && !dns.IsTimeout:
		return "The name " + host + " cannot be found. Check the endpoint."
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &network) && network.Timeout():
		return host + " did not answer in time."
	case errors.As(err, &hostname):
		return "The certificate of " + host + " is for another name."
	case errors.As(err, &authority):
		return "The certificate of " + host + " is from an unknown authority. Set the CA file if it is your own."
	case errors.As(err, &invalid), errors.As(err, &verify):
		return "The certificate of " + host + " is not valid."
	case errors.Is(err, http.ErrSchemeMismatch), errors.As(err, &record), errors.As(err, &request) && request.Op == "remote error":
		return "No secure connection to " + host + " is possible. Check whether the endpoint begins with http or https."
	case errors.Is(err, syscall.ECONNREFUSED):
		return host + " refused the connection. Check the address and the port."
	case errors.As(err, &request):
		return host + " cannot be reached."
	}
	return s.notStorage()
}

func (s *s3Source) notStorage() string {
	return s.host() + " did not answer as an S3 storage does. Check the endpoint."
}

func localS3Host(host string) bool {
	return strings.EqualFold(host, "localhost") || net.ParseIP(host) != nil && net.ParseIP(host).IsLoopback()
}
