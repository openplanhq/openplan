import { Navigate, useSearchParams } from "react-router";
import { LogIn } from "lucide-react";
import { ssoLoginURL } from "../api/client";
import { clearLoginAttempts, loginLoopDetected, recordLoginAttempt } from "./loginAttempts";
import AuthCard, { AuthCardTitle } from "./AuthCard";
import CookiesBlockedCard from "./CookiesBlockedCard";
import { reauthAt } from "./reauthAt";
import { useMeQuery } from "./useMeQuery";
import { Button } from "@/components/ui/button";
import { CardContent, CardHeader } from "@/components/ui/card";

/** Where a sign-in with no return_to lands. The index route redirects onward. */
const defaultReturnTo = "/";

// Any base works: the question is whether the string stays relative to
// whatever it is resolved against, and a protocol-relative one escapes every
// base equally. Using a fixed one keeps the check independent of where the app
// happens to be served from.
const relativeBase = "https://return-to.invalid";

// return_to decides where the browser goes with a fresh session, so it is an
// open redirect until it is bounded. Only an in-app path is allowed, and
// nothing under /v1, which is the API — /v1/auth/login in particular would
// restart sign-in the moment it succeeded.
//
// The leading slash is not enough on its own to keep a path on this origin.
// `//host` is protocol-relative, and so is `/\host`: the URL parser folds a
// backslash into a slash for http(s), so the browser reads it as a host too.
// Rather than enumerate the spellings, this resolves the string with the same
// parser location.assign() will use and asks where it landed — an origin that
// survives that round trip cannot be talked out of the app.
//
// The server applies the same rule to the copy it receives (authentication.SafeReturnTo).
// Both check, so neither side has to trust the other to have done it.
function safeReturnTo(raw: string | null): string {
  if (!raw || !raw.startsWith("/")) return defaultReturnTo;
  // The parser drops control characters before it decides what the string
  // means, so a value carrying them navigates somewhere other than the value
  // that was checked. Refuse them rather than validate one string and hand
  // location.assign() a different one.
  if (/[\u0000-\u001f\u007f]/.test(raw)) return defaultReturnTo;

  // The server routes on the decoded path, and SafeReturnTo checks that one:
  // to it /%761/auth/login is /v1/auth/login and ..%2f is a traversal. The URL
  // parser keeps both encoded, so the path is checked decoded here too, and an
  // escape that doesn't decode is refused rather than guessed at.
  let path: string;
  try {
    if (new URL(raw, relativeBase).origin !== relativeBase) return defaultReturnTo;
    path = decodeURIComponent(raw.split(/[?#]/, 1)[0]);
  } catch {
    return defaultReturnTo;
  }

  // A traversal segment makes the path something other than it looks like:
  // `/stacks/../v1/auth/login` is under /v1 once resolved.
  if (path.split("/").some((segment) => segment === "." || segment === "..")) return defaultReturnTo;
  if (path === "/v1" || path.startsWith("/v1/")) return defaultReturnTo;
  return raw;
}

/**
 * The sign-in screen: one button that hands the browser to the identity
 * provider. openplan asks for no credential itself, so there is nothing to
 * type here. Someone whose session is active never sees it: they go to the
 * page they were headed for.
 *
 * It sits outside SessionProvider: everything under "/" needs a session to
 * render, and this is the screen you see because you do not have one. It is a
 * button rather than an automatic redirect so that landing here never spends a
 * trip to the provider on its own.
 */
export default function SignInScreen() {
  const [searchParams] = useSearchParams();
  const returnTo = safeReturnTo(searchParams.get("return_to"));
  // Asked again when its tab is come back to, since another may have signed in.
  const { data: me, isFetched } = useMeQuery({ refetchOnWindowFocus: "always" });

  // Reached only after sign-ins that completed at the provider and that the
  // browser then failed to remember. A spent count means every trip came back
  // with a session and the cookie never survived it.
  const cookiesBlocked = loginLoopDetected();

  const handleSignIn = () => {
    recordLoginAttempt();
    globalThis.location.assign(ssoLoginURL(returnTo));
  };

  const handleRetry = () => {
    clearLoginAttempts();
    globalThis.location.reload();
  };

  if (!isFetched) return null;

  // A session in its last minute was sent here to sign in again, so it stays.
  const renewing = reauthAt(me) <= Date.now();
  if (me && !renewing) {
    return <Navigate to={returnTo} replace />;
  }

  if (cookiesBlocked) {
    return (
      <CookiesBlockedCard onRetry={handleRetry} />
    );
  }

  return (
    <AuthCard>
      <CardHeader>
        <p className="font-mono text-meta tracking-wide text-muted-foreground uppercase">openplan</p>
        <AuthCardTitle>Sign in</AuthCardTitle>
      </CardHeader>
      <CardContent>
        <Button className="w-full pointer-coarse:h-11" onClick={handleSignIn} data-testid="signin-submit">
          <LogIn />
          Sign in
        </Button>
      </CardContent>
    </AuthCard>
  );
}
