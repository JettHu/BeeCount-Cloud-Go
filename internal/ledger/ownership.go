// Package ledger implements ledger rules independently of HTTP transport.
package ledger

import (
	"errors"
	"strings"
)

var (
	ErrMissing  = errors.New("Ledger not found")
	ErrTarget   = errors.New("Target user is not a member of this ledger")
	ErrAlready  = errors.New("Target is already the owner")
	ErrConflict = errors.New("Target has a ledger with this ID")
	ErrEmpty    = errors.New("new_owner_user_id is required")
	ErrInvalid  = errors.New("missing target")
)

type Member struct {
	ID      string  `json:"user_id"`
	Email   string  `json:"email"`
	Display *string `json:"display_name"`
	Role    string  `json:"role"`
	Joined  string  `json:"joined_at"`
	Inviter *string `json:"invited_by_user_id"`
	Self    bool    `json:"is_self"`
	Avatar  *string `json:"avatar_url"`
	Version int     `json:"avatar_version"`
}
type Ownership interface {
	OwnedID(external, user string) (string, error)
	Eligible(id, user, external string) (bool, bool, error)
	Reassign(id, owner, target string) error
	Members(id, viewer string) ([]Member, error)
}
type Transfer struct {
	ID, Next string
	Members  []Member
}

func ChangeOwner(repo Ownership, external, actor, target string) (Transfer, error) {
	var result Transfer
	if target == "" {
		return result, ErrInvalid
	}
	id, err := repo.OwnedID(external, actor)
	if err != nil {
		return result, err
	}
	target = strings.TrimSpace(target)
	if target == "" {
		return result, ErrEmpty
	}
	if target == actor {
		return result, ErrAlready
	}
	member, conflict, err := repo.Eligible(id, target, external)
	if err != nil {
		return result, err
	}
	if !member {
		return result, ErrTarget
	}
	if conflict {
		return result, ErrConflict
	}
	if err = repo.Reassign(id, actor, target); err != nil {
		return result, err
	}
	members, err := repo.Members(id, actor)
	if err != nil {
		return result, err
	}
	owners := 0
	for _, m := range members {
		if m.Role == "owner" {
			owners++
			if m.ID != target {
				return result, errors.New("incorrect owner")
			}
		}
	}
	if owners != 1 {
		return result, errors.New("expected exactly one owner")
	}
	return Transfer{id, target, members}, nil
}
