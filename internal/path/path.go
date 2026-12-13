package path

import (
	"path/filepath"
	"strings"

	"git.tatikoma.dev/corpix/atlas/errors"
)

func At[T string | []string](base string, paths T) (T, error) {
	var zero T

	switch p := any(&paths).(type) {
	case *string:
		var err error
		*p, err = at(base, *p)
		if err != nil {
			return zero, err
		}

	case *[]string:
		out := make([]string, len(*p))
		for i, path := range *p {
			v, err := at(base, path)
			if err != nil {
				return zero, err
			}
			out[i] = v
		}
		*p = out
	}

	return paths, nil
}

func at(base, path string) (string, error) {
	if path == "" || strings.ContainsRune(path, 0) {
		return "", errors.Errorf(
			"path %q must be nonempty and contain no NUL",
			path,
		)
	}
	if filepath.IsAbs(path) {
		return path, nil
	}
	return filepath.Join(base, path), nil
}
