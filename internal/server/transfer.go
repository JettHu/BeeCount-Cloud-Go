package server

import (
	domain "github.com/JettHu/BeeCount-Cloud-Go/internal/ledger"
	"github.com/JettHu/BeeCount-Cloud-Go/internal/store"
	"slices"
)

type roleChange struct {
	ledger ledger
	next   string
}

func (c roleChange) events() [2]M {
	event := func(uid, role string) M {
		return M{"type": "member_change", "ledgerId": c.ledger.external, "changeType": "role_changed", "userId": uid, "newRole": role}
	}
	return [2]M{event(c.next, "owner"), event(c.ledger.owner, "editor")}
}

func (s *server) transfer(u session, ext, target string) ([]domain.Member, error) {
	s.transfers.Lock()
	defer s.transfers.Unlock()
	var result domain.Transfer
	err := store.Within(s.ctx, s.db, func(tx *store.Tx) error {
		var err error
		result, err = domain.ChangeOwner(tx, ext, u.uid, target)
		return err
	})
	if err != nil {
		return nil, err
	}
	change := roleChange{ledger{id: result.ID, external: ext, owner: u.uid}, result.Next}
	for _, p := range s.peers(false) {
		if !slices.ContainsFunc(result.Members, func(m domain.Member) bool { return m.ID == p.user.uid }) {
			continue
		}
		select {
		case p.roles <- change:
		default:
			p.close()
		}
	}
	return withAvatars(result.Members), nil
}
