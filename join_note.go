package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf8"
)

const (
	joinAnswerBytes = 16 << 10
	joinNoteBytes   = 64 << 10
)

type joinAnswer struct {
	heading   string
	text      string
	cut       string
	missing   bool
	truncated bool
}

// joinNote is the note for a step that waits for several steps: their
// answers, each from the results of its own run. lanes has the line of each
// parent by its name.
func joinNote(s *settings, parents []stepRef, lanes map[string]string) (string, error) {
	name := s.str("harness", "join_note")
	if name == "" {
		return "", nil
	}
	templatePath := s.path(name)
	template, err := os.ReadFile(templatePath)
	if err != nil {
		return "", err
	}
	pattern := strings.ReplaceAll(string(template), "{count}", strconv.Itoa(len(parents)))
	places := strings.Count(pattern, "{answers}")
	withoutAnswers := strings.ReplaceAll(pattern, "{answers}", "")
	if len(withoutAnswers) > joinNoteBytes {
		return "", fmt.Errorf("harness.join_note %s exceeds %d bytes", templatePath, joinNoteBytes)
	}
	if places == 0 {
		return strings.TrimSpace(pattern), nil
	}

	answers := make([]joinAnswer, 0, len(parents))
	for _, ref := range parents {
		parent := ref.Step
		path := filepath.Join(s.folder("results"), ref.Run, outputName(parent, ".md"))
		absolute, err := filepath.Abs(path)
		if err != nil {
			return "", err
		}
		answer, missing, cut, err := readJoinAnswer(path)
		if err != nil {
			return "", err
		}
		heading := "## " + parent
		if lane := lanes[parent]; lane != "" {
			heading = "## Chain " + lane + " — " + parent
		}
		item := joinAnswer{heading: heading, text: answer, missing: missing, truncated: cut}
		item.cut = "[cut: the whole answer is in " + absolute + "]"
		answers = append(answers, item)
	}

	answerLimit := (joinNoteBytes - len(withoutAnswers)) / places
	block, err := joinAnswers(answers, answerLimit)
	if err != nil {
		return "", err
	}
	note := strings.TrimSpace(strings.ReplaceAll(pattern, "{answers}", block))
	if len(note) > joinNoteBytes {
		return "", fmt.Errorf("join note exceeds %d bytes", joinNoteBytes)
	}
	return note, nil
}

func readJoinAnswer(path string) (text string, missing, cut bool, err error) {
	file, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return "", true, false, nil
	}
	if err != nil {
		return "", false, false, err
	}
	defer file.Close()
	raw, err := io.ReadAll(io.LimitReader(file, joinAnswerBytes+1))
	if err != nil {
		return "", false, false, err
	}
	prefix := validJoinPrefix(raw, min(len(raw), joinAnswerBytes))
	return string(prefix), false, len(prefix) < len(raw), nil
}

func validJoinPrefix(raw []byte, limit int) []byte {
	end := 0
	for end < limit {
		_, size := utf8.DecodeRune(raw[end:limit])
		if size == 1 && raw[end] >= utf8.RuneSelf {
			break
		}
		end += size
	}
	return raw[:end]
}

func joinAnswers(answers []joinAnswer, limit int) (string, error) {
	minimum := make([]int, len(answers))
	for i, answer := range answers {
		minimum[i] = len(answer.heading) + 2 + len(joinAnswerMinimum(answer))
		if i > 0 {
			minimum[i] += 2
		}
	}
	minimumLeft := 0
	for _, size := range minimum {
		minimumLeft += size
	}
	if minimumLeft > limit {
		return "", fmt.Errorf("join note leaves %d bytes for answers, need at least %d", limit, minimumLeft)
	}

	var block strings.Builder
	for i, answer := range answers {
		minimumLeft -= minimum[i]
		if i > 0 {
			block.WriteString("\n\n")
		}
		block.WriteString(answer.heading)
		block.WriteString("\n\n")
		bodyLimit := limit - block.Len() - minimumLeft
		block.WriteString(joinAnswerBody(answer, bodyLimit))
	}
	return block.String(), nil
}

func joinAnswerMinimum(answer joinAnswer) string {
	switch {
	case answer.missing:
		return "(no answer was saved)"
	case answer.truncated:
		return answer.cut
	case answer.text == "":
		return ""
	default:
		return answer.cut
	}
}

func joinAnswerBody(answer joinAnswer, limit int) string {
	if answer.missing {
		return "(no answer was saved)"
	}
	if !answer.truncated && len(answer.text) <= limit {
		return answer.text
	}
	cut := answer.cut
	separator := "\n\n"
	if len(answer.text) == 0 || limit <= len(cut) {
		return cut
	}
	prefix := validJoinPrefix([]byte(answer.text), min(len(answer.text), limit-len(separator)-len(cut)))
	if len(prefix) == 0 {
		return cut
	}
	return string(prefix) + separator + cut
}
