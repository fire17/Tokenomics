package main

import "flag"

// cliFlags holds every value bound to a `tokenomics` command-line flag. It is the
// SINGLE registration source (VAL-DOCS-001): run() binds it for real execution and
// the man-page generator walks the same *flag.FlagSet, so `man/tokenomics.1` and
// `--help` can never drift from the registered flag set.
type cliFlags struct {
	showVersion   bool
	showHelp      bool
	asJSON        bool
	tuiMode       bool
	inlineMode    bool
	reconfigure   bool
	provider      string
	font          string
	watch         bool
	dev           bool
	resumeView    string
	reloaded      bool
	dynamicColors bool
	authorRec     bool
	msgServer     string
	msgState      string
	msgDevID      string
	msgInsecure   bool
}

// registerFlags registers every `tokenomics` flag on fs, binding each to a field of
// the returned cliFlags. It is the one place flags are declared; both run() and the
// man generator (`tokenomics gen-man`) call it, so the man page is generated from the
// exact flag registry the binary parses (VAL-DOCS-001).
func registerFlags(fs *flag.FlagSet) *cliFlags {
	f := &cliFlags{}
	fs.BoolVar(&f.showVersion, "version", false, "print version and exit")
	fs.BoolVar(&f.showHelp, "help", false, "print help and exit")
	fs.BoolVar(&f.showHelp, "h", false, "print help and exit (shorthand)")
	fs.BoolVar(&f.asJSON, "json", false, "print the snapshot as JSON (headless contract) and exit")
	fs.BoolVar(&f.tuiMode, "tui", false, "force the fullscreen (alt-screen) dashboard")
	fs.BoolVar(&f.inlineMode, "inline", false, "force the inline (scrolling) dashboard")
	fs.BoolVar(&f.reconfigure, "reconfigure", false, "re-run the first-run setup questionnaire")
	fs.BoolVar(&f.reconfigure, "init", false, "re-run the first-run setup questionnaire (alias)")
	fs.StringVar(&f.provider, "provider", "native", "usage data provider: native (default) or ccusage")
	fs.StringVar(&f.font, "font", "", "banner FIGlet font (e.g. alligator2, roman); unknown → safe fallback")
	fs.BoolVar(&f.watch, "watch", false, "start the dashboard in watch mode (live refresh; toggle with 'w')")
	fs.BoolVar(&f.dev, "dev", true, "dev-mode auto-reload (re-exec) when the binary is rebuilt — ON by default in the feel-test phase (ctrl+r toggles at runtime; pass --dev=false to disable)")
	fs.StringVar(&f.resumeView, "resume-view", "", "reopen this view after a dev-mode reload (internal: dashboard|menu|compare|rating)")
	fs.BoolVar(&f.reloaded, "reloaded", false, "internal: mark this process as a dev-mode reload (shows the ~20s reload banner)")
	fs.BoolVar(&f.dynamicColors, "dynamic-colors", false, "start with the dynamic score-band banner gradient (toggle at runtime with 'C'; default is the static cyan→purple)")
	fs.BoolVar(&f.authorRec, "author", false, "author a new local recommendation (also reachable with 'a' in the recs menu)")
	fs.BoolVar(&f.authorRec, "author-rec", false, "author a new local recommendation (alias)")
	// Messaging sync transport (W-MSG-QUEUE): the `agent sync` flag idiom.
	// Empty --msg-server ⇒ messaging stays local-only (the queue-only offline
	// default, DESIGN §5.2); the queue then drains when a server is configured.
	fs.StringVar(&f.msgServer, "msg-server", "", "control-plane base URL for messaging sync, e.g. https://host:8443 (empty: messaging stays local-only)")
	fs.StringVar(&f.msgState, "msg-state", "", "enrolled agent state dir for the pinned mTLS messaging transport (optional)")
	fs.StringVar(&f.msgDevID, "msg-dev-id", "", "dev-auth stand-in identity for messaging sync (X-Dev-ID header; dev/test only)")
	fs.BoolVar(&f.msgInsecure, "msg-insecure", false, "skip TLS verification for messaging sync (dev/test only)")
	return f
}
