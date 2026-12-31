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
	if !s.defaultTemplate(section, key) {
		return path, nil, err
	}
	text, err = shippedTemplates.ReadFile(defaults()[section][key].(string))
	return path, text, err
}

// defaultTemplate reports whether a setting of templateSettings names its default file.
func (s *settings) defaultTemplate(section, key string) bool {
	return s.path(s.str(section, key)) == s.path(defaults()[section][key].(string))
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
