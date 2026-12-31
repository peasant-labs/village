package handler

import (
	_ "embed"
	"slices"
	"testing"
)

//go:embed testdata/publish_size_text.yaml
var publishSizeTextYAML []byte

func TestPublishSizeText(t *testing.T) {
	fixture, err := decodeFixtureDocument[struct {
		RequiredNames []string `yaml:"required_names"`
		Cases         []struct {
			Name  string `yaml:"name"`
			Size  int64  `yaml:"size"`
			Limit int64  `yaml:"limit"`
			Text  string `yaml:"text"`
		} `yaml:"cases"`
	}](publishSizeTextYAML)
	if err != nil {
		t.Fatalf("decode the publish size text fixture: %v", err)
	}
	var names []string
	for _, c := range fixture.Cases {
		names = append(names, c.Name)
		t.Run(c.Name, func(t *testing.T) {
			if c.Size <= c.Limit {
				t.Fatalf("size %d is not over the limit %d", c.Size, c.Limit)
			}
			if got := sizeOverLimit(c.Size, c.Limit); got != c.Text {
				t.Fatalf("size text = %q, want %q", got, c.Text)
			}
		})
	}
	if len(names) == 0 || !slices.Equal(names, fixture.RequiredNames) {
		t.Fatalf("cases %v do not match required_names %v", names, fixture.RequiredNames)
	}
}
