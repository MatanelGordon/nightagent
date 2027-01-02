package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"
)

const (
	answersReadMax = 1 << 20  // the reader looks at the last 1 MiB of the file
	answerLineMax  = 64 << 10 // a longer line is a bad line
)

// projectPastAnswer is one line of results/.projects/answers/<id>.jsonl: a JSON
// object and a newline. The grill step of a later release writes the lines.
// A key that is not listed here is ignored, because a later release may add one.
type projectPastAnswer struct {
	Question string `json:"question"`
	Answer   string `json:"answer"`
	// By says who gave the answer: "you" typed or picked it, "default" is the
	// suggestion that was left as it was, "decided" is "decide for me".
	By  string    `json:"by"`
	Run string    `json:"run"` // "" when the prompt was only stored
	At  time.Time `json:"at"`
}

// projectAnswersPath is the file of the past answers of one project. It is
// beside the projects file and stays when the project is removed.
func projectAnswersPath(s *settings, id string) string {
	return filepath.Join(filepath.Dir(projectsPath(s)), "answers", id+".jsonl")
}

// readProjectAnswers returns the newest answers first, at most most of them, as
// they are in the file. skipped counts the bad lines of the part that was read.
// A missing file is no answers. A read makes neither the file nor its folder.
func readProjectAnswers(s *settings, id string, most int) (answers []projectPastAnswer, skipped int, err error) {
	if !sourceIDPattern.MatchString(id) {
		return nil, 0, fmt.Errorf("the project ID %q cannot name a file", id)
	}
	data, err := readAnswersTail(projectAnswersPath(s, id))
	if err != nil {
		return nil, 0, err
	}
	var all []projectPastAnswer
	for _, line := range bytes.Split(data, []byte("\n")) {
		line = bytes.TrimSuffix(line, []byte("\r"))
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		if answer, ok := parseProjectAnswer(line); ok {
			all = append(all, answer)
		} else {
			skipped++
		}
	}
	answers = []projectPastAnswer{}
	for i := len(all) - 1; i >= 0 && len(answers) < most; i-- {
		answers = append(answers, all[i])
	}
	return answers, skipped, nil
}

// readAnswersTail reads the last 1 MiB of the file. A first line that the cut
// broke is left out. When the cut falls between two lines, that line is whole.
func readAnswersTail(path string) ([]byte, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", path)
	}
	start := max(info.Size()-answersReadMax, 0)
	from := max(start-1, 0)
	data, err := io.ReadAll(io.NewSectionReader(f, from, info.Size()-from))
	if err != nil {
		return nil, err
	}
	if start == 0 {
		return data, nil
	}
	// The byte before the cut is read too, so this is its first byte when the cut
	// falls between two lines.
	if i := bytes.IndexByte(data, '\n'); i >= 0 {
		return data[i+1:], nil
	}
	return nil, nil
}

// parseProjectAnswer is false for a line that is not one whole, valid answer.
func parseProjectAnswer(line []byte) (projectPastAnswer, bool) {
	var a projectPastAnswer
	if len(line) > answerLineMax || !utf8.Valid(line) {
		return a, false
	}
	dec := json.NewDecoder(bytes.NewReader(line))
	if dec.Decode(&a) != nil || dec.Decode(&struct{}{}) != io.EOF {
		return a, false
	}
	switch a.By {
	case "you", "default", "decided":
	default:
		return a, false
	}
	ok := strings.TrimSpace(a.Question) != "" && strings.TrimSpace(a.Answer) != "" && !a.At.IsZero()
	return a, ok
}
