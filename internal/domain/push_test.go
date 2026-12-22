package domain_test

import (
	"errors"
	"slices"
	"testing"

	"github.com/pj-hoakari/tolo-notification/internal/domain"
)

func TestNewPushValidatesInput(t *testing.T) {
	t.Parallel()

	for name, tt := range map[string]struct {
		tenant, event, title string
		recipients           []string
		want                 error
	}{
		"complete":        {"tenant", "event", "title", []string{"user-1"}, nil},
		"no tenant":       {" ", "event", "title", []string{"user-1"}, domain.ErrTenantRequired},
		"no event":        {"tenant", "", "title", []string{"user-1"}, domain.ErrEventRequired},
		"no title":        {"tenant", "event", "", []string{"user-1"}, domain.ErrTitleRequired},
		"no recipients":   {"tenant", "event", "title", nil, domain.ErrRecipientsRequired},
		"empty recipient": {"tenant", "event", "title", []string{"user-1", ""}, domain.ErrRecipientsRequired},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			_, err := domain.NewPush(tt.tenant, tt.event, tt.recipients, domain.PushMessage{Title: tt.title})
			if !errors.Is(err, tt.want) {
				t.Errorf("NewPush() error = %v, want %v", err, tt.want)
			}
		})
	}
}

func TestNewPushNamesEachRecipientOnce(t *testing.T) {
	t.Parallel()

	push, err := domain.NewPush("tenant", "event", []string{"user-2", "user-1", "user-2"}, domain.PushMessage{Title: "title"})
	if err != nil {
		t.Fatalf("NewPush() error = %v", err)
	}

	if want := []string{"user-2", "user-1"}; !slices.Equal(push.RecipientUserIDs, want) {
		t.Errorf("recipients = %v, want %v", push.RecipientUserIDs, want)
	}
}
