// Package arrangement plans, validates, writes, verifies, and reads back song
// timelines on Ableton Live's Arrangement view.
package arrangement

import (
	"context"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/actionerr"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/live"
)

const (
	MaxSongSections    = 64
	MaxSongSectionBars = 64
	MaxSongBars        = 400
	MaxSongSectionName = 40
)

// SongSection is one stretch of a song: a scene for Bars bars.
type SongSection struct {
	SceneIndex int    `json:"scene_index" jsonschema:"Scene that plays during this section" schema:"minimum=0"`
	Bars       int    `json:"bars" jsonschema:"Length of the section in bars" schema:"minimum=1,maximum=64"`
	Name       string `json:"name,omitempty" jsonschema:"Section name, e.g. Intro or Hook 1 (default: the scene's name)"`
}

// InvalidSongPlan builds an actionable invalid_song_plan error.
func InvalidSongPlan(format string, args ...any) error {
	return actionerr.New("invalid_song_plan", fmt.Sprintf(format, args...),
		"Fix that and call again. Nothing in Live was touched.")
}

// ValidateSections checks everything about a song section list that can be
// verified without contacting Ableton Live.
func ValidateSections(sections []SongSection) error {
	if n := len(sections); n < 1 || n > MaxSongSections {
		return InvalidSongPlan("a song takes 1 to %d sections, got %d", MaxSongSections, n)
	}
	total := 0
	for i, section := range sections {
		if section.SceneIndex < 0 {
			return InvalidSongPlan("sections[%d]: scene_index must be 0 or more", i)
		}
		if section.Bars < 1 || section.Bars > MaxSongSectionBars {
			return InvalidSongPlan("sections[%d]: bars must be 1 to %d, got %d", i, MaxSongSectionBars, section.Bars)
		}
		if utf8.RuneCountInString(strings.TrimSpace(section.Name)) > MaxSongSectionName {
			return InvalidSongPlan("sections[%d]: name must be %d characters or fewer", i, MaxSongSectionName)
		}
		total += section.Bars
	}
	if total > MaxSongBars {
		return InvalidSongPlan("the song is %d bars long; %d is the most one pass takes", total, MaxSongBars)
	}
	return nil
}

// ResolveSections verifies every referenced scene exists in Live and fills in
// missing section names from the scene's name or a 1-based fallback.
func ResolveSections(ctx context.Context, client *live.Client, sections []SongSection) ([]SongSection, error) {
	names, err := client.SceneNames(ctx)
	if err != nil {
		return nil, fmt.Errorf("get scene names: %w", err)
	}
	out := make([]SongSection, len(sections))
	for i, section := range sections {
		if section.SceneIndex >= len(names) {
			return nil, actionerr.New("song_target_missing",
				fmt.Sprintf("sections[%d] names scene %d, but the set has %d scenes", i, section.SceneIndex, len(names)),
				"Call ableton_get_scene_names and use the indices it lists. Nothing in Live was touched.")
		}
		section.Name = strings.TrimSpace(section.Name)
		if section.Name == "" {
			section.Name = strings.TrimSpace(names[section.SceneIndex])
		}
		if section.Name == "" {
			section.Name = fmt.Sprintf("Section %d", i+1)
		}
		out[i] = section
	}
	return out, nil
}
