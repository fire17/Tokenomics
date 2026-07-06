// Package economics holds the pure scoring seams: the compounding tokenomics
// multiplier (a function of the ACTIVE-METHOD SET, VAL-ECON-002) and the
// rating-grade mapping. Keeping scoring a pure function of an explicit method
// set — not a single hardcoded "current" score — makes side-by-side and mock
// views (0-optimization / current / arbitrary mock) trivial to add later.
//
// This is a core engine package (VAL-ARCH-001): standard library only, never a
// presentation/TUI package.
package economics
