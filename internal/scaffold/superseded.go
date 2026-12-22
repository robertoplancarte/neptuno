package scaffold

import (
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"strings"
)

// superseded are the SHA-256 sums of the templates that earlier neptunos
// wrote some of AgentFiles from. A project's copy that matches one was never
// edited, so WriteAgentFiles replaces it with today's.
//
// When you change one of these templates, add the sum of the version you
// are replacing: git show HEAD:<template> | shasum -a 256
var superseded = map[string][]string{
	".claude/skills/neptuno-record-tests/SKILL.md": {
		"73f89ba62f8e67a343b610ef6421c1d841591eea7bec86d2f1feec2e53cc27ca",
		"754a5501ce3cd9269678b989d5ea7141b35a60e37abb265cbefab3fb02ccba31",
		"8027d4286bd14e223ce999dd7cf2f560a9958b69a8f5aa9e1fcf200725cfdfed",
		"852b459fbfe7feab7125c724d257f24ffdc9d9b99daa30d99e4416441b45a9b6",
		"e9e3410e2835a67b36fcc33613b68df88a916ad378194d1d1878eed87d5fbcfc",
		"ec3eea678ff102bcf87254611629babc4388b693ca7296771d5a9e404349e60c",
	},
	".claude/skills/neptuno-system-tests/SKILL.md": {
		"2dc9972a5c69cf10c8e3af6f1af173e500eedcdde33db538375c3ce470c5549e",
		"2e70e9da5ee79ab6afd3e5665225b110d79acff9a738a14f6e653a89841c4ba0",
		"4ac8e85bc27f8819208b5f7ce0583b5119c1d9b2e01096f253fc1d4bc84ac9eb",
		"60578c62924538e985d89334afa0d77dc7ed36e8d520a11ef581294c47292115",
		"85fcdbd5567a482b3219b39ce8572ceebc5c9bcc8a2362fd34f7658ed02141ac",
		"adb75e7acaa94722aded55296105e945124c96570c7cbeb8a643bcd1ab0defdd",
		"d64a3b4a5a39494498e24d295d48636a1e6ef2788417fb51624aaf424f715093",
		"e98427d8a5581210972c50094f2d000dccb2da400a613771a86ece548d009449",
	},
	".claude/commands/record.md": {
		"89d8e10cb713a186cb508cea32e71f78e3510709a69db52cbfe88e6910ab71f6",
		"8eb893800facbde8f12803fbc7bb6b99bcf3ee7497f085cc0f96a7b9638a37c3",
		"cef4e788508c3a366f3f3990951ad55a5a63786dbf3b79565ef07836a9e23d11",
	},
}

// isSuperseded reports whether existing is what an earlier neptuno wrote at
// path in the project called name.
func isSuperseded(path, name string, existing []byte) bool {
	// These templates name the project once, at the end of their heading.
	src := strings.Replace(string(existing), " in "+name+"\n", " in {{.Name}}\n", 1)
	sum := sha256.Sum256([]byte(src))
	return slices.Contains(superseded[path], hex.EncodeToString(sum[:]))
}
