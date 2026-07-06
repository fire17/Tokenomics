// Package goldentest is the SINGLE source of truth for every JSON-contract
// golden comparison in the repo (VAL-GOLDEN-001). Each golden test routes its
// byte comparison through this package (Assert / AssertFile / AssertJSON); there
// is no per-test hand comparison and no third-party golden dependency
// (goldie/approvaltests) — pure stdlib (P12/P22).
//
// Regeneration is a first-class, deliberate act: run with the -goldenupdate test
// flag (or set UPDATE_GOLDEN in the environment, which `make golden-update`
// does) to rewrite the target files, then run again with neither to confirm a
// clean compare. A golden mismatch on the compare path is a CONTRACT change:
// treat it as intentional only alongside a schema-version bump.
//
// The canonical layout is <pkg>/testdata/golden/<name> — the layout
// VAL-GOLDEN-001 mandates and the OS×arch portability rule (VAL-GOLDEN-002) pins
// via .gitattributes `*.golden -text eol=lf`. Assert targets exactly that path.
// AssertFile takes an explicit path for goldens that live elsewhere (a golden
// produced by one package but owned by another's testdata dir, or a pre-existing
// testdata/<name> layout being migrated onto the helper in place).
package goldentest
