package policy

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hillfolk/dockreaper/app/config"
)

func TestCheckExclusion(t *testing.T) {
	ev, err := NewEvaluatorWithHostname(config.ExcludePolicy{
		ProtectSelf: true,
		Keywords:    []string{"postgres", "Redis", "prod"},
		Labels: map[string]string{
			"dockreaper.keep": "true",
			"protected":       "*",
		},
		NamePatterns:  []string{"db-*", "re:^critical-[0-9]+$"},
		ImagePatterns: []string{"ghcr.io/myorg/*"},
	}, "abc123def456")
	require.NoError(t, err)

	tests := []struct {
		name       string
		meta       ResourceMeta
		wantExcl   bool
		wantSubstr string
	}{
		{
			name:       "built-in bridge network",
			meta:       ResourceMeta{Type: "network", ID: "n1", Names: []string{"bridge"}},
			wantExcl:   true,
			wantSubstr: "built-in",
		},
		{
			name:       "self container by hostname prefix",
			meta:       ResourceMeta{Type: "container", ID: "abc123def4567890", Names: []string{"agent-runner"}},
			wantExcl:   true,
			wantSubstr: "self protection",
		},
		{
			name:       "self container by name",
			meta:       ResourceMeta{Type: "container", ID: "other123", Names: []string{"my-dockreaper-1"}},
			wantExcl:   true,
			wantSubstr: "self protection",
		},
		{
			name:       "exact label match",
			meta:       ResourceMeta{Type: "container", ID: "c1", Names: []string{"app"}, Labels: map[string]string{"dockreaper.keep": "true"}},
			wantExcl:   true,
			wantSubstr: "dockreaper.keep=true",
		},
		{
			name:       "wildcard label match",
			meta:       ResourceMeta{Type: "image", ID: "img1", Names: []string{"foo:1"}, Labels: map[string]string{"protected": "anything"}},
			wantExcl:   true,
			wantSubstr: "protected=anything",
		},
		{
			name:       "keyword matches container name case-insensitively",
			meta:       ResourceMeta{Type: "container", ID: "c2", Names: []string{"My-Postgres-Primary"}},
			wantExcl:   true,
			wantSubstr: `keyword "postgres"`,
		},
		{
			name:       "keyword matches image",
			meta:       ResourceMeta{Type: "container", ID: "c3", Names: []string{"cache"}, Image: "redis:7-alpine"},
			wantExcl:   true,
			wantSubstr: `keyword "redis"`,
		},
		{
			name:       "keyword matches compose project label",
			meta:       ResourceMeta{Type: "container", ID: "c4", Names: []string{"web"}, Labels: map[string]string{"com.docker.compose.project": "prod-billing"}},
			wantExcl:   true,
			wantSubstr: `keyword "prod"`,
		},
		{
			name:       "name glob pattern",
			meta:       ResourceMeta{Type: "container", ID: "c5", Names: []string{"db-analytics"}},
			wantExcl:   true,
			wantSubstr: "name pattern",
		},
		{
			name:       "name regex pattern",
			meta:       ResourceMeta{Type: "container", ID: "c6", Names: []string{"critical-42"}},
			wantExcl:   true,
			wantSubstr: "name pattern",
		},
		{
			name:       "image pattern on image tags",
			meta:       ResourceMeta{Type: "image", ID: "img2", Names: []string{"ghcr.io/myorg/service:v1"}},
			wantExcl:   true,
			wantSubstr: "image pattern",
		},
		{
			name:     "non-matching container is allowed",
			meta:     ResourceMeta{Type: "container", ID: "c7", Names: []string{"ephemeral-worker"}, Image: "alpine:3.20"},
			wantExcl: false,
		},
		{
			name:     "custom network is allowed",
			meta:     ResourceMeta{Type: "network", ID: "n2", Names: []string{"temp-net"}},
			wantExcl: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			excl, reason := ev.CheckExclusion(tc.meta)
			assert.Equal(t, tc.wantExcl, excl)
			if tc.wantSubstr != "" {
				assert.Contains(t, reason, tc.wantSubstr)
			}
		})
	}
}
