package tools

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/audition"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/mcpserver"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/taste"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/variation"
)

type TasteInput struct {
	Action     string                 `json:"action" jsonschema:"Action: get (summarize saved preferences, recent audition choices, and next suggestions), record_preference (record drum/bass/scene/mix/fx A/B preference), or record_audition_choice (record what the listener picked in an ableton_audition)" schema:"enum=get,enum=record_preference,enum=record_audition_choice"`
	Instrument string                 `json:"instrument,omitempty" jsonschema:"For record_preference: drum, bass, scene, mix, or fx"`
	Variation  string                 `json:"variation,omitempty" jsonschema:"For record_preference: variation that was compared (e.g. groove, lift, volume, bypass)"`
	Preferred  string                 `json:"preferred,omitempty" jsonschema:"For record_preference: source or variation"`
	Topic      string                 `json:"topic,omitempty" jsonschema:"For record_audition_choice: what the audition was about (1-80 characters)"`
	Options    []AuditionChoiceOption `json:"options,omitempty" jsonschema:"For record_audition_choice: every variant the listener heard (2-8)"`
	Chosen     string                 `json:"chosen,omitempty" jsonschema:"For record_audition_choice: label of the variant the listener picked (X when keeping current state)"`
	Note       string                 `json:"note,omitempty" jsonschema:"Optional listener note (max 500 characters)"`
}

type TastePreferenceOutput struct {
	Instrument string `json:"instrument"`
	Variation  string `json:"variation"`
	Preferred  string `json:"preferred"`
	Note       string `json:"note,omitempty"`
}

type TasteSummary struct {
	Instrument string `json:"instrument"`
	Variation  string `json:"variation"`
	Accepted   int    `json:"accepted"`
	Rejected   int    `json:"rejected"`
}

type AuditionChoiceOption struct {
	Label       string `json:"label" jsonschema:"The label the listener heard, e.g. X or P"`
	Description string `json:"description" jsonschema:"What that variant changed (1-60 characters)"`
}

// AuditionChoiceOutput is one recorded choice, shaped for reading back.
type AuditionChoiceOutput struct {
	Topic             string   `json:"topic"`
	Chosen            string   `json:"chosen"`
	ChosenDescription string   `json:"chosen_description"`
	Others            []string `json:"others,omitempty"` // "label: description" of what it was chosen over
	Note              string   `json:"note,omitempty"`
	RecordedOn        string   `json:"recorded_on"`
}

type TasteProfileOutput struct {
	ProfilePath             string                 `json:"profile_path"`
	PreferencesRecorded     int                    `json:"preferences_recorded"`
	Summaries               []TasteSummary         `json:"summaries"`
	NextSuggestions         []string               `json:"next_suggestions"`
	AuditionChoicesRecorded int                    `json:"audition_choices_recorded"`
	RecentAuditionChoices   []AuditionChoiceOutput `json:"recent_audition_choices,omitempty"`
	RecordedPreference      *TastePreferenceOutput `json:"recorded_preference,omitempty"`
	RecordedAuditionChoice  *AuditionChoiceOutput  `json:"recorded_audition_choice,omitempty"`
}

const recentAuditionChoices = 10

type TasteStore interface {
	Record(preference taste.Preference) (taste.Profile, error)
	RecordAuditionChoice(choice taste.AuditionChoice) (taste.Profile, error)
	Load() (taste.Profile, error)
	Path() string
}

var tasteInstrumentOrder = []string{"bass", "drum", "fx", "mix", "scene"}

func newAbletonTaste(store TasteStore) mcpserver.Tool {
	return mcpserver.MustNewTool(mcpserver.Spec[TasteInput, TasteProfileOutput]{
		Name:        "ableton_taste",
		Description: "Ableton Live: read or update the persistent listener taste profile on disk — summarize saved preferences and recent audition choices (action=get), record an A/B variation preference (action=record_preference), or record a multi-variant ableton_audition choice (action=record_audition_choice). Never record a choice on your own; only record after the listener has heard and stated their choice.",
		Annotations: mcpserver.Mutation(),
		Handler: func(ctx context.Context, in TasteInput) (TasteProfileOutput, error) {
			if store == nil {
				return TasteProfileOutput{}, errors.New("taste store is not configured")
			}
			switch strings.ToLower(strings.TrimSpace(in.Action)) {
			case "get":
				return loadTasteProfile(store)
			case "record_preference":
				pref, err := validateTastePreference(in)
				if err != nil {
					return TasteProfileOutput{}, err
				}
				profile, err := store.Record(pref)
				if err != nil {
					return TasteProfileOutput{}, err
				}
				out := tasteProfileOutput(profile, store.Path())
				out.RecordedPreference = &TastePreferenceOutput{
					Instrument: pref.Instrument,
					Variation:  pref.Variation,
					Preferred:  pref.Preferred,
					Note:       pref.Note,
				}
				return out, nil
			case "record_audition_choice":
				choice, err := validateAuditionChoice(in)
				if err != nil {
					return TasteProfileOutput{}, err
				}
				profile, err := store.RecordAuditionChoice(choice)
				if err != nil {
					return TasteProfileOutput{}, err
				}
				out := tasteProfileOutput(profile, store.Path())
				recorded := auditionChoiceOutput(profile.AuditionChoices[len(profile.AuditionChoices)-1])
				out.RecordedAuditionChoice = &recorded
				return out, nil
			default:
				return TasteProfileOutput{}, fmt.Errorf("action must be get, record_preference, or record_audition_choice, got %q", in.Action)
			}
		},
	})
}

func loadTasteProfile(store TasteStore) (TasteProfileOutput, error) {
	if store == nil {
		return TasteProfileOutput{}, errors.New("taste store is not configured")
	}
	profile, err := store.Load()
	if err != nil {
		return TasteProfileOutput{}, err
	}
	return tasteProfileOutput(profile, store.Path()), nil
}

func validateAuditionChoice(input TasteInput) (taste.AuditionChoice, error) {
	topic := strings.TrimSpace(input.Topic)
	if n := utf8.RuneCountInString(topic); n < 1 || n > 80 {
		return taste.AuditionChoice{}, errors.New("topic must be 1 to 80 characters")
	}
	if n := len(input.Options); n < audition.MinVariants || n > audition.MaxVariants {
		return taste.AuditionChoice{}, fmt.Errorf("options must list the %d to %d variants the listener heard, got %d", audition.MinVariants, audition.MaxVariants, n)
	}
	note := strings.TrimSpace(input.Note)
	if utf8.RuneCountInString(note) > 500 {
		return taste.AuditionChoice{}, errors.New("note must be 500 characters or fewer")
	}

	choice := taste.AuditionChoice{Topic: topic, Note: note}
	seen := map[string]bool{}
	wanted := strings.ToLower(strings.TrimSpace(input.Chosen))
	for i, option := range input.Options {
		label := strings.TrimSpace(option.Label)
		description := strings.TrimSpace(option.Description)
		if n := utf8.RuneCountInString(label); n < 1 || n > audition.MaxLabelLen {
			return taste.AuditionChoice{}, fmt.Errorf("options[%d]: label must be 1 to %d characters", i, audition.MaxLabelLen)
		}
		if n := utf8.RuneCountInString(description); n < 1 || n > audition.MaxDescLen {
			return taste.AuditionChoice{}, fmt.Errorf("option %s: description must be 1 to %d characters", label, audition.MaxDescLen)
		}
		key := strings.ToLower(label)
		if seen[key] {
			return taste.AuditionChoice{}, fmt.Errorf("label %q is used twice", label)
		}
		seen[key] = true
		if key == wanted {
			choice.Chosen = label
		}
		choice.Options = append(choice.Options, taste.AuditionOption{Label: label, Description: description})
	}
	if choice.Chosen == "" {
		return taste.AuditionChoice{}, fmt.Errorf("chosen names %q, which is not one of the options", input.Chosen)
	}
	return choice, nil
}

func auditionChoiceOutput(choice taste.AuditionChoice) AuditionChoiceOutput {
	out := AuditionChoiceOutput{
		Topic:      choice.Topic,
		Chosen:     choice.Chosen,
		Note:       choice.Note,
		RecordedOn: choice.RecordedAt.Format("2006-01-02"),
	}
	for _, option := range choice.Options {
		if option.Label == choice.Chosen {
			out.ChosenDescription = option.Description
		} else {
			out.Others = append(out.Others, option.Label+": "+option.Description)
		}
	}
	return out
}

func validateTastePreference(input TasteInput) (taste.Preference, error) {
	instrument := strings.ToLower(strings.TrimSpace(input.Instrument))
	v := strings.ToLower(strings.TrimSpace(input.Variation))
	preferred := strings.ToLower(strings.TrimSpace(input.Preferred))
	note := strings.TrimSpace(input.Note)

	if err := validateTasteInstrumentVariation(instrument, v); err != nil {
		return taste.Preference{}, err
	}
	if preferred != "source" && preferred != "variation" {
		return taste.Preference{}, errors.New("preferred must be source or variation")
	}
	if utf8.RuneCountInString(note) > 500 {
		return taste.Preference{}, errors.New("note must be 500 characters or fewer")
	}
	return taste.Preference{
		Instrument: instrument,
		Variation:  v,
		Preferred:  preferred,
		Note:       note,
	}, nil
}

func validateTasteInstrumentVariation(instrument, v string) error {
	switch instrument {
	case "drum":
		if !variation.IsDrumVariation(v) {
			return errors.New("drum variation must be groove, density, or fill")
		}
	case "bass":
		if !variation.IsBassVariation(v) {
			return errors.New("bass variation must be octave_up, octave_down, staccato, or groove")
		}
	case "scene":
		if !variation.IsSceneVariation(v) {
			return errors.New("scene variation must be lift or pullback")
		}
	case "mix":
		if v != "volume" {
			return errors.New("mix variation must be volume")
		}
	case "fx":
		if v != "bypass" {
			return errors.New("fx variation must be bypass")
		}
	default:
		return errors.New("instrument must be drum, bass, scene, mix, or fx")
	}
	return nil
}

func tasteProfileOutput(profile taste.Profile, path string) TasteProfileOutput {
	type counter struct {
		instrument string
		variation  string
		accepted   int
		rejected   int
	}

	counts := make(map[string]*counter)
	for _, preference := range profile.Preferences {
		key := preference.Instrument + "\x00" + preference.Variation
		item, ok := counts[key]
		if !ok {
			item = &counter{instrument: preference.Instrument, variation: preference.Variation}
			counts[key] = item
		}
		if preference.Preferred == "variation" {
			item.accepted++
		} else {
			item.rejected++
		}
	}

	summaries := make([]TasteSummary, 0, len(counts))
	for _, item := range counts {
		summaries = append(summaries, TasteSummary{
			Instrument: item.instrument,
			Variation:  item.variation,
			Accepted:   item.accepted,
			Rejected:   item.rejected,
		})
	}
	sort.Slice(summaries, func(i, j int) bool {
		if summaries[i].Instrument == summaries[j].Instrument {
			return summaries[i].Variation < summaries[j].Variation
		}
		return summaries[i].Instrument < summaries[j].Instrument
	})

	var recent []AuditionChoiceOutput
	for i := len(profile.AuditionChoices) - 1; i >= 0 && len(recent) < recentAuditionChoices; i-- {
		recent = append(recent, auditionChoiceOutput(profile.AuditionChoices[i]))
	}

	return TasteProfileOutput{
		ProfilePath:             path,
		PreferencesRecorded:     len(profile.Preferences),
		Summaries:               summaries,
		NextSuggestions:         nextTasteSuggestions(summaries),
		AuditionChoicesRecorded: len(profile.AuditionChoices),
		RecentAuditionChoices:   recent,
	}
}

func nextTasteSuggestions(summaries []TasteSummary) []string {
	byInstrument := map[string]map[string]int{}
	for _, instrument := range tasteInstrumentOrder {
		byInstrument[instrument] = map[string]int{}
	}
	for _, summary := range summaries {
		if _, ok := byInstrument[summary.Instrument]; ok {
			byInstrument[summary.Instrument][summary.Variation] = summary.Accepted + summary.Rejected
		}
	}

	suggestions := make([]string, 0, len(tasteInstrumentOrder))
	for _, instrument := range tasteInstrumentOrder {
		next := leastComparedVariation(instrument, byInstrument[instrument])
		suggestions = append(suggestions,
			fmt.Sprintf("Try a %s %s variation next; it has been compared least often.", instrument, next),
		)
	}
	return suggestions
}

func leastComparedVariation(instrument string, counts map[string]int) string {
	candidates := variation.VariationsFor(instrument)
	next := candidates[0]
	for _, candidate := range candidates[1:] {
		if counts[candidate] < counts[next] {
			next = candidate
		}
	}
	return next
}
