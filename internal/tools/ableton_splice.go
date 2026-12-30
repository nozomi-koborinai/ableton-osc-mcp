package tools

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/live"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/mcpserver"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/splice"
)

type SpliceLibrarySettings struct {
	ConfiguredPath string
}

type GetSpliceLibraryOutput struct {
	Path   string `json:"path,omitempty"`
	Source string `json:"source"`
	Exists bool   `json:"exists"`
	Hint   string `json:"hint,omitempty"`
	Note   string `json:"note"`
}

type SearchSpliceSamplesInput struct {
	Query      string `json:"query,omitempty" jsonschema:"Substring match against sample name or relative path"`
	MaxResults *int   `json:"max_results,omitempty" jsonschema:"Max matches to return (default 20, max 50)" schema:"minimum=1,maximum=50"`
}

type SearchSpliceSamplesOutput struct {
	LibraryPath string          `json:"library_path"`
	Query       string          `json:"query,omitempty"`
	Samples     []splice.Sample `json:"samples"`
	Note        string          `json:"note"`
}

type LoadSpliceSampleInput struct {
	AbsolutePath string `json:"absolute_path,omitempty" jsonschema:"Absolute path from ableton_search_splice_samples"`
	RelativePath string `json:"relative_path,omitempty" jsonschema:"Path relative to the resolved Splice library root"`
	TrackIndex   int    `json:"track_index" jsonschema:"Destination audio track index" schema:"minimum=0"`
	ClipIndex    int    `json:"clip_index" jsonschema:"Session clip slot index" schema:"minimum=0"`
	Fire         bool   `json:"fire,omitempty" jsonschema:"Fire the clip after loading"`
}

type LoadSpliceSampleOutput struct {
	TrackIndex   int    `json:"track_index"`
	ClipIndex    int    `json:"clip_index"`
	AbsolutePath string `json:"absolute_path"`
	Fired        bool   `json:"fired"`
	Note         string `json:"note"`
}

func newAbletonGetSpliceLibrary(settings SpliceLibrarySettings) mcpserver.Tool {
	return mcpserver.MustNewTool(mcpserver.Spec[EmptyInput, GetSpliceLibraryOutput]{
		Name:        "ableton_get_splice_library",
		Description: "Locate the local Splice content folder (synced downloads only; does not call the Splice cloud API)",
		Annotations: mcpserver.ReadOnly(),
		Handler: func(ctx context.Context, _ EmptyInput) (GetSpliceLibraryOutput, error) {
			return getSpliceLibrary(settings.ConfiguredPath), nil
		},
	})
}

func newAbletonSearchSpliceSamples(settings SpliceLibrarySettings) mcpserver.Tool {
	return mcpserver.MustNewTool(mcpserver.Spec[SearchSpliceSamplesInput, SearchSpliceSamplesOutput]{
		Name:        "ableton_search_splice_samples",
		Description: "Search audio files under the local Splice library folder (already downloaded/synced samples only)",
		Annotations: mcpserver.ReadOnly(),
		Handler: func(ctx context.Context, input SearchSpliceSamplesInput) (SearchSpliceSamplesOutput, error) {
			return searchSpliceSamples(settings.ConfiguredPath, input)
		},
	})
}

func newAbletonLoadSpliceSample(client *live.Client, settings SpliceLibrarySettings) mcpserver.Tool {
	return mcpserver.MustNewTool(mcpserver.Spec[LoadSpliceSampleInput, LoadSpliceSampleOutput]{
		Name:        "ableton_load_splice_sample",
		Description: "Load a local Splice audio file into an empty session clip slot on an audio track (requires Live 12.0.5+ and the AbletonOSC browser patch)",
		Annotations: mcpserver.Mutation(),
		Handler: func(ctx context.Context, input LoadSpliceSampleInput) (LoadSpliceSampleOutput, error) {
			return loadSpliceSample(ctx, client, settings.ConfiguredPath, input)
		},
	})
}

func getSpliceLibrary(configured string) GetSpliceLibraryOutput {
	lib, err := splice.Resolve(configured)
	if err != nil {
		return GetSpliceLibraryOutput{
			Path:   lib.Path,
			Source: lib.Source,
			Exists: false,
			Hint:   err.Error(),
			Note:   "Cloud Splice search/download is not supported. Sync samples in the Splice desktop app, then point ABLETON_OSC_SPLICE_PATH at that folder if auto-detect fails.",
		}
	}
	return GetSpliceLibraryOutput{
		Path:   lib.Path,
		Source: lib.Source,
		Exists: true,
		Note:   "Local synced Splice library only. Use ableton_search_splice_samples, then ableton_load_splice_sample on an audio track.",
	}
}

func searchSpliceSamples(configured string, input SearchSpliceSamplesInput) (SearchSpliceSamplesOutput, error) {
	lib, err := splice.Resolve(configured)
	if err != nil {
		return SearchSpliceSamplesOutput{}, err
	}
	maxResults := 0
	if input.MaxResults != nil {
		maxResults = *input.MaxResults
	}
	samples, err := splice.Search(lib.Path, input.Query, maxResults)
	if err != nil {
		return SearchSpliceSamplesOutput{}, err
	}
	return SearchSpliceSamplesOutput{
		LibraryPath: lib.Path,
		Query:       strings.TrimSpace(input.Query),
		Samples:     samples,
		Note:        "These files are already on disk. Load one with ableton_load_splice_sample (audio track, Live 12.0.5+).",
	}, nil
}

func loadSpliceSample(ctx context.Context, client *live.Client, configured string, input LoadSpliceSampleInput) (LoadSpliceSampleOutput, error) {
	if input.TrackIndex < 0 {
		return LoadSpliceSampleOutput{}, errors.New("track_index must be >= 0")
	}
	if input.ClipIndex < 0 {
		return LoadSpliceSampleOutput{}, errors.New("clip_index must be >= 0")
	}
	abs, err := resolveSpliceSamplePath(configured, input.AbsolutePath, input.RelativePath)
	if err != nil {
		return LoadSpliceSampleOutput{}, err
	}

	hasClip, err := client.SlotHasClip(ctx, input.TrackIndex, input.ClipIndex)
	if err != nil {
		return LoadSpliceSampleOutput{}, fmt.Errorf("check target slot: %w", err)
	}
	if hasClip {
		return LoadSpliceSampleOutput{}, errors.New("clip_index must be an empty slot")
	}

	if err := client.CreateAudioClip(ctx, input.TrackIndex, input.ClipIndex, abs); err != nil {
		return LoadSpliceSampleOutput{}, fmt.Errorf("create audio clip failed (browser patch + Live 12.0.5+ required): %w", err)
	}

	fired := false
	if input.Fire {
		if err := client.FireClipSlot(ctx, input.TrackIndex, input.ClipIndex); err != nil {
			return LoadSpliceSampleOutput{}, fmt.Errorf("fire clip: %w", err)
		}
		fired = true
	}
	return LoadSpliceSampleOutput{
		TrackIndex:   input.TrackIndex,
		ClipIndex:    input.ClipIndex,
		AbsolutePath: abs,
		Fired:        fired,
		Note:         "Loaded from local disk into a session audio clip.",
	}, nil
}

func resolveSpliceSamplePath(configured, absolutePath, relativePath string) (string, error) {
	absolutePath = strings.TrimSpace(absolutePath)
	relativePath = strings.TrimSpace(relativePath)
	if absolutePath == "" && relativePath == "" {
		return "", errors.New("absolute_path or relative_path is required")
	}
	if absolutePath != "" {
		if !filepath.IsAbs(absolutePath) {
			return "", errors.New("absolute_path must be absolute")
		}
		return filepath.Clean(absolutePath), nil
	}
	lib, err := splice.Resolve(configured)
	if err != nil {
		return "", err
	}
	if relativePath == "" || relativePath == "." {
		return "", errors.New("relative_path is empty")
	}
	abs := filepath.Clean(filepath.Join(lib.Path, filepath.FromSlash(relativePath)))
	rel, err := filepath.Rel(lib.Path, abs)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", errors.New("relative_path must stay inside the Splice library")
	}
	return abs, nil
}
