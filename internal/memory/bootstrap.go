package memory

import (
	"context"
	"strings"
)

// AddBootstrapNotes inserts member facts with source=bootstrap.
// It does not update or delete existing rows. The member row must already exist.
func (s *Store) AddBootstrapNotes(ctx context.Context, memberID string, bodies []string) error {
	if s == nil || s.BaseURL == "" || memberID == "" {
		return nil
	}
	rows := make([]map[string]any, 0, len(bodies))
	for _, body := range bodies {
		body = strings.TrimSpace(body)
		if body == "" {
			continue
		}
		rows = append(rows, s.noteFields(ctx, memberID, body, "bootstrap"))
	}
	if len(rows) == 0 {
		return nil
	}
	if err := s.post(ctx, "companion_memory_entries", rows, "return=minimal"); err != nil {
		return err
	}
	s.forget()
	return nil
}
