package main

import (
	"embed"
	"errors"
	"io/fs"
	"os"
)

// shippedTemplates are the files of templates/, so that a program without the
// folder beside its configuration, as in a container, still has them.
//
//go:embed templates
var shippedTemplates embed.FS

// readTemplate reads the file that a setting of templateSettings names, and
// gives its path for messages. While the setting names its default file and
// nothing is there, the shipped text of that file answers. A file that is there
// always wins, and any other path that cannot be read is an error, so that a
// mistyped path does not go unnoticed.
func (s *settings) readTemplate(section, key string) (path string, text []byte, err error) {
	path = s.path(s.str(section, key))
	text, err = os.ReadFile(path)
	if !errors.Is(err, fs.ErrNotExist) {
		return path, text, err
	}
	shipped, _ := defaults()[section][key].(string)
	if path != s.path(shipped) {
		return path, nil, err
	}
	if text, shippedErr := shippedTemplates.ReadFile(shipped); shippedErr == nil {
		return path, text, nil
	}
	return path, nil, err
}

// templateProblem is why a template cannot be read, without the path that the
// message around it already names.
func templateProblem(err error) error {
	var path *fs.PathError
	if errors.As(err, &path) {
		return path.Err
	}
	return err
}
