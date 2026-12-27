package service

// loginThemes gives a registered app its own look on aio's login, signup and
// account pages, beyond a brand colour and icon: client id -> theme name.
// The web app has a stylesheet for each name (web/src/lib/login-themes.ts).
// Only the presentation changes; the pages' fields and flow are the same.
var loginThemes = map[string]string{
	"sejar": "sejar",
}

// LoginTheme is the theme for a client id, "" (aio's own look) for any
// other app. The id must come from the server's auth request or registered
// client, never from a link.
func LoginTheme(clientID string) string {
	return loginThemes[clientID]
}
