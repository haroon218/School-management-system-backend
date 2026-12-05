package activities

import (
	"testing"

	"github.com/google/uuid"

	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/rbac"
)

func TestCanRemovePoints(t *testing.T) {
	me, other := uuid.New(), uuid.New()
	awarder := &auth.Principal{UserID: me, Perms: rbac.NewSet(permHouses)}
	manager := &auth.Principal{UserID: me, Perms: rbac.NewSet(permManage)}
	for _, c := range []struct {
		name string
		p    *auth.Principal
		by   *uuid.UUID
		want bool
	}{
		{"own award", awarder, &me, true},
		{"someone else's", awarder, &other, false},
		{"giver unknown", awarder, nil, false},
		{"manager", manager, &other, true},
		{"lost the permission", &auth.Principal{UserID: me}, &me, false},
	} {
		if got := canRemovePoints(c.p, c.by); got != c.want {
			t.Errorf("%s: got %v", c.name, got)
		}
	}
}
