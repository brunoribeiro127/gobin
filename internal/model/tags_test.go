package model_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/brunoribeiro127/gobin/internal/model"
)

func TestTags_Set(t *testing.T) {
	t.Parallel()

	const allowed = ", only letters, numbers, _ and . are allowed"

	cases := map[string]struct {
		value       string
		expected    model.Tags
		expectedErr string
	}{
		"success-one":        {value: "sqlite", expected: model.Tags{"sqlite"}},
		"success-several":    {value: "sqlite_fts5,go1.27,É", expected: model.Tags{"sqlite_fts5", "go1.27", "É"}},
		"error-empty":        {value: "", expectedErr: `invalid build tag ""` + allowed},
		"error-empty-item":   {value: "sqlite,,json", expectedErr: `invalid build tag ""` + allowed},
		"error-space":        {value: "sqlite json", expectedErr: `invalid build tag "sqlite json"` + allowed},
		"error-other-symbol": {value: "sqlite;json", expectedErr: `invalid build tag "sqlite;json"` + allowed},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			var tags model.Tags
			err := tags.Set(tc.value)
			if tc.expectedErr != "" {
				require.EqualError(t, err, tc.expectedErr)
				return
			}

			require.NoError(t, err)
			assert.Equal(t, tc.expected, tags)
		})
	}
}

func TestTags_String(t *testing.T) {
	t.Parallel()

	cases := map[string]struct {
		tags     model.Tags
		expected string
	}{
		"none":    {tags: nil, expected: ""},
		"one":     {tags: model.Tags{"sqlite"}, expected: "sqlite"},
		"several": {tags: model.Tags{"sqlite", "json"}, expected: "sqlite,json"},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tc.expected, tc.tags.String())
		})
	}
}

func TestTags_Type(t *testing.T) {
	t.Parallel()

	var tags model.Tags
	assert.Equal(t, "tags", tags.Type())
}
