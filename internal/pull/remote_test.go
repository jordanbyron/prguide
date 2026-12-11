package pull_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/jordanbyron/prguide/internal/pull"
)

func TestRemoteRepo(t *testing.T) {
	cases := map[string]string{
		"https://github.com/acme/widgets.git":  "acme/widgets",
		"https://github.com/acme/widgets/":     "acme/widgets",
		"git@github.com:acme/widgets.git":      "acme/widgets",
		"ssh://git@github.com/acme/widgets":    "acme/widgets",
		"ssh://git@github.com:22/acme/widgets": "acme/widgets",
		"work:acme/widgets":                    "acme/widgets",
		"/srv/git/widgets.git":                 "git/widgets",
		"widgets":                              "",
	}
	for remote, want := range cases {
		t.Run(remote, func(t *testing.T) {
			require.Equal(t, want, pull.RemoteRepo(remote))
		})
	}
}
