package expr

import "strings"

const FixturePrefix = "fixture."

func IsFixture(ref string) bool { return strings.HasPrefix(ref, FixturePrefix) }

func FixtureName(ref string) string { return strings.TrimPrefix(ref, FixturePrefix) }
