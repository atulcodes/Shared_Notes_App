// Package rbac defines user types and the permissions each one grants.
//
// Code must check permissions (Can), never user types directly, so a feature
// can be opened up to another user type by editing the grants table only.
//
// To add a feature-gated capability:
//  1. add a Permission constant below,
//  2. grant it to the user types that should have it in `grants`,
//  3. check it with user.Can(rbac.YourPermission) on the server and
//     can("your:permission") in the web client (it receives the list from /api/me).
//
// To add a user type: add a constant, list it in `grants` and `All`, and add a
// migration that extends the users.user_type CHECK constraint.
package rbac

import "slices"

type UserType string

const (
	Admin   UserType = "admin"
	Std     UserType = "std"
	Premium UserType = "premium"
)

// Default is the type given to newly registered users.
const Default = Std

// All lists every valid user type, in display order.
var All = []UserType{Std, Premium, Admin}

type Permission string

const (
	// AccessAllNotes: open, edit, share, unshare and delete any note,
	// whether or not it is shared with you.
	AccessAllNotes Permission = "notes:all"
	// ManageUsers: list users and notes, change user types, delete users.
	ManageUsers Permission = "users:manage"
)

// grants is the single source of truth for who may do what. Std and Premium
// currently share the baseline abilities every signed-in user has (create
// notes, view or edit notes shared with them); premium-only features get a
// Permission and are granted here.
var grants = map[UserType][]Permission{
	Std:     {},
	Premium: {},
	Admin:   {AccessAllNotes, ManageUsers},
}

func (t UserType) Valid() bool {
	_, ok := grants[t]
	return ok
}

// Can reports whether the user type has the permission.
func (t UserType) Can(p Permission) bool {
	return slices.Contains(grants[t], p)
}

// Permissions returns the type's permissions (never nil, for JSON).
func (t UserType) Permissions() []Permission {
	return append([]Permission{}, grants[t]...)
}
