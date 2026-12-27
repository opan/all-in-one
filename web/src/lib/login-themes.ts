// Looks an app can have on aio's login, signup and account pages, beyond a
// brand colour and icon. aio's server picks the theme from the registered
// client (internal/oidc/service/themes.go); a name not listed here means
// aio's own look. Each theme's stylesheet is scoped to [data-login-theme].

import "./login-themes/sejar/sejar.css";
import sejarLogo from "./login-themes/sejar/diko.svg";

export interface LoginTheme {
	name: string;
	logo: string;
}

const themes: Record<string, LoginTheme> = {
	sejar: { name: "sejar", logo: sejarLogo },
};

export function loginTheme(name: string | undefined | null): LoginTheme | null {
	return (name && Object.hasOwn(themes, name) && themes[name]) || null;
}
