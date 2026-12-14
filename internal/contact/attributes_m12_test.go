package contact

import (
	"errors"
	"fmt"
	"strings"
	"testing"
)

// TestValidateAttributesRejectsOver8KiBJSONB proves M12.
func TestValidateAttributesRejectsOver8KiBJSONB(t *testing.T) {
	attrs := make(map[string]string, 20)
	for i := range 20 {
		attrs[fmt.Sprintf("attr_key_%02d", i)] = strings.Repeat("v", 450)
	}
	if err := ValidateAttributes(attrs); !errors.Is(err, ErrAttributesTooLarge) {
		t.Fatalf("ValidateAttributes(>8KiB JSONB) = %v, want ErrAttributesTooLarge", err)
	}
}
