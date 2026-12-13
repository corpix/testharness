package config

import (
	"strings"
	"time"

	"git.tatikoma.dev/corpix/atlas/errors"
)

func asciiRune(r rune) bool {
	return r < ' ' || r == 127
}

func Duration(s *string, field string, dst *time.Duration) error {
	if s == nil {
		return nil
	}
	n, err := time.ParseDuration(*s)
	if err != nil || n < 0 {
		return errors.Errorf("%s must be a nonnegative Go duration", field)
	}
	*dst = n
	return nil
}

func IsNonEmptyASCII(s string) bool {
	return strings.TrimSpace(s) != "" && strings.IndexFunc(s, asciiRune) == -1
}
