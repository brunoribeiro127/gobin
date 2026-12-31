package model

import (
	"fmt"
	"strings"
	"unicode"
)

// Tags is a list of build tags. It implements the [flag.Value] interface, where
// they are separated by commas.
type Tags []string

// String returns the tags separated by commas.
func (t *Tags) String() string {
	return strings.Join(*t, ",")
}

// Set sets the tags from a string.
func (t *Tags) Set(value string) error {
	*t = strings.Split(value, ",")
	return t.Validate()
}

// Type returns the type of the tags.
func (t *Tags) Type() string {
	return "tags"
}

// Validate checks that the tags only have characters that can be used in the build
// constraints of a file. Go ignores the other tags without any warning.
func (t *Tags) Validate() error {
	for _, tag := range *t {
		if tag == "" || strings.ContainsFunc(tag, func(r rune) bool {
			return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '_' && r != '.'
		}) {
			return fmt.Errorf("invalid build tag %q, only letters, numbers, _ and . are allowed", tag)
		}
	}

	return nil
}
