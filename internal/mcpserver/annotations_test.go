package mcpserver

import "testing"

func TestAnnotationPresets(t *testing.T) {
	tests := []struct {
		name        string
		ann         Annotations
		wantRO      bool
		wantDest    bool
		wantIdem    bool
		wantOpen    bool
		wantTitle   string
		wantClassed bool
	}{
		{
			name:        "readOnly",
			ann:         ReadOnly().WithTitle("Get Tempo"),
			wantRO:      true,
			wantDest:    false,
			wantIdem:    false,
			wantOpen:    true,
			wantTitle:   "Get Tempo",
			wantClassed: true,
		},
		{
			name:        "idempotent",
			ann:         Idempotent(),
			wantRO:      false,
			wantDest:    false,
			wantIdem:    true,
			wantOpen:    true,
			wantClassed: true,
		},
		{
			name:        "destructive",
			ann:         Destructive(),
			wantRO:      false,
			wantDest:    true,
			wantIdem:    false,
			wantOpen:    true,
			wantClassed: true,
		},
		{
			name:        "destructiveIdempotent",
			ann:         DestructiveIdempotent(),
			wantRO:      false,
			wantDest:    true,
			wantIdem:    true,
			wantOpen:    true,
			wantClassed: true,
		},
		{
			name:        "mutation",
			ann:         Mutation(),
			wantRO:      false,
			wantDest:    false,
			wantIdem:    false,
			wantOpen:    true,
			wantClassed: true,
		},
		{
			name:        "closedWorld",
			ann:         ReadOnly().WithOpenWorld(false),
			wantRO:      true,
			wantDest:    false,
			wantIdem:    false,
			wantOpen:    false,
			wantClassed: true,
		},
		{
			name:        "readOnlyWinsOverDestructive",
			ann:         Annotations{ReadOnly: true, Destructive: true},
			wantRO:      true,
			wantDest:    false,
			wantIdem:    false,
			wantOpen:    true,
			wantClassed: true,
		},
		{
			name:        "unclassifiedFallbackIsCautious",
			ann:         Annotations{},
			wantRO:      false,
			wantDest:    true,
			wantIdem:    false,
			wantOpen:    true,
			wantClassed: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.ann.IsClassified(); got != tc.wantClassed {
				t.Errorf("IsClassified() = %v, want %v", got, tc.wantClassed)
			}
			got := tc.ann.ToMCP()
			if got.Title != tc.wantTitle {
				t.Errorf("Title = %q, want %q", got.Title, tc.wantTitle)
			}
			if got.ReadOnlyHint == nil || *got.ReadOnlyHint != tc.wantRO {
				t.Errorf("ReadOnlyHint = %v, want %v", got.ReadOnlyHint, tc.wantRO)
			}
			if got.DestructiveHint == nil || *got.DestructiveHint != tc.wantDest {
				t.Errorf("DestructiveHint = %v, want %v", got.DestructiveHint, tc.wantDest)
			}
			if got.IdempotentHint == nil || *got.IdempotentHint != tc.wantIdem {
				t.Errorf("IdempotentHint = %v, want %v", got.IdempotentHint, tc.wantIdem)
			}
			if got.OpenWorldHint == nil || *got.OpenWorldHint != tc.wantOpen {
				t.Errorf("OpenWorldHint = %v, want %v", got.OpenWorldHint, tc.wantOpen)
			}
		})
	}
}
