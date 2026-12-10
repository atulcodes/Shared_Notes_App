package rbac

import "testing"

func TestGrants(t *testing.T) {
	cases := []struct {
		t    UserType
		p    Permission
		want bool
	}{
		{Admin, AccessAllNotes, true},
		{Admin, ManageUsers, true},
		{Std, AccessAllNotes, false},
		{Std, ManageUsers, false},
		{Premium, AccessAllNotes, false},
		{Premium, ManageUsers, false},
		{UserType("bogus"), ManageUsers, false},
	}
	for _, c := range cases {
		if got := c.t.Can(c.p); got != c.want {
			t.Errorf("%s.Can(%s) = %v, want %v", c.t, c.p, got, c.want)
		}
	}
}

func TestEveryTypeIsValidAndListed(t *testing.T) {
	if len(All) != len(grants) {
		t.Fatalf("All has %d types, grants has %d", len(All), len(grants))
	}
	for _, ut := range All {
		if !ut.Valid() {
			t.Errorf("%s not valid", ut)
		}
		if ut.Permissions() == nil {
			t.Errorf("%s permissions must not be nil", ut)
		}
	}
	if UserType("root").Valid() || !Default.Valid() {
		t.Fatal("validity check broken")
	}
}
