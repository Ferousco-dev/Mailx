package emailtemplate

import (
	"errors"
	"fmt"
	"strings"
	"testing"
)

// TestRenderEnforcesMaxSubjectLenAndBroadcastVariablesJSONBound proves M12.
func TestRenderEnforcesMaxSubjectLenAndBroadcastVariablesJSONBound(t *testing.T) {
	_, err := Render("Hello {{big}}", "ok", "", map[string]string{"big": strings.Repeat("a", MaxSubjectLen)})
	if !errors.Is(err, ErrTooLarge) {
		t.Fatalf("oversized rendered subject = %v, want ErrTooLarge", err)
	}

	vars := make(map[string]string, 4)
	for i := range 4 {
		vars[fmt.Sprintf("k%d", i)] = strings.Repeat("x", 2500)
	}
	if err := ValidateBroadcastVariables(vars); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("oversized broadcast variables JSONB = %v, want ErrTooLarge", err)
	}
}
