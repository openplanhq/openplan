import { useState } from "react";
import type { FormEvent, ReactNode } from "react";
import { Link, useSearchParams } from "react-router-dom";
import { useMutation, useQuery } from "@tanstack/react-query";
import { approveDeviceAuthorization, denyDeviceAuthorization, getDeviceAuthorization } from "../api/client";
import { apiErrorMessage, classifyQueryError } from "../api/problems";
import { queryKeys } from "../api/queryKeys";
import type { DeviceAuthorization } from "../api/types";
import { Detail, DetailList } from "../shared/DetailList";
import ErrorLine from "../shared/ErrorLine";
import Field from "../shared/Field";
import { inputClass } from "../shared/fieldClass";
import { formatTimestamp } from "../shared/formatTimestamp";
import LoadError from "../shared/LoadError";
import LoadingLine from "../shared/LoadingLine";
import { buttonClass } from "../shared/buttonClass";
import { useAuth } from "./AuthContext";
import AuthCard, { AuthCardTitle } from "./AuthCard";
import { Button } from "@/components/ui/button";
import { CardContent, CardHeader } from "@/components/ui/card";
import { Input } from "@/components/ui/input";

// The letters a code is made of: no vowels, so no code spells a word, and
// none of the letters that read as a digit.
const CODE = /^[BCDFGHJKLMNPQRSTVWXZ]{8}$/;

// A code as the server keeps it, from however it was typed or pasted:
// capitals, without the hyphen or spaces. Null for what could not be one, so
// a slip of the keyboard is caught here rather than spent on a request.
function readCode(typed: string): string | null {
  const letters = typed.toUpperCase().replace(/[\s-]/g, "");
  return CODE.test(letters) ? letters : null;
}

function showCode(letters: string): string {
  return `${letters.slice(0, 4)}-${letters.slice(4)}`;
}

// "7 days", "12 hours": a session bound in the largest unit that divides it.
function span(seconds: number): string {
  const count = (size: number, unit: string) => `${seconds / size} ${unit}${seconds / size === 1 ? "" : "s"}`;
  if (seconds % 86_400 === 0) return count(86_400, "day");
  if (seconds % 3_600 === 0) return count(3_600, "hour");
  return count(60, "minute");
}

function Frame({ title, children }: { title: string; children: ReactNode }) {
  return (
    <AuthCard className="max-w-100">
      <CardHeader>
        <p className="font-mono text-caption tracking-wide text-muted-foreground uppercase">openplan</p>
        <AuthCardTitle>{title}</AuthCardTitle>
      </CardHeader>
      <CardContent className="grid gap-4">{children}</CardContent>
    </AuthCard>
  );
}

/**
 * Where `openplan login` sends a person: the command line prints a code and
 * this address, and waits. Approving here signs it in as whoever is signed in
 * to this browser, so the page says who that is, which machine asked and how
 * long the command line will stay signed in before it offers the button.
 *
 * The code rides in the URL (?code=), which is how the link the command line
 * prints arrives already filled in, and how a reload keeps its place.
 */
export default function CliSignInScreen() {
  const [searchParams, setSearchParams] = useSearchParams();
  const typed = searchParams.get("code");

  if (typed === null) {
    return <EnterCode onCode={(code) => setSearchParams({ code: showCode(code) })} />;
  }
  const code = readCode(typed);
  if (code === null) {
    return <NotWaiting code={typed} onAnother={() => setSearchParams({})} />;
  }
  // Keyed by the code, so another code starts from nothing decided.
  return <Decide key={code} code={code} onAnother={() => setSearchParams({})} />;
}

function EnterCode({ onCode }: { onCode: (code: string) => void }) {
  const { me, logout } = useAuth();
  const [typed, setTyped] = useState("");
  const [error, setError] = useState("");

  const handleSubmit = (event: FormEvent) => {
    event.preventDefault();
    const code = readCode(typed);
    if (code === null) {
      setError("A code is eight letters, like WDJB-MJHT. Check what your terminal printed.");
      return;
    }
    onCode(code);
  };

  return (
    <Frame title="Sign in to the openplan CLI">
      <p className="text-meta text-muted-foreground">Enter the code your terminal is showing.</p>
      <form className="grid gap-4" onSubmit={handleSubmit} noValidate>
        <Field id="cli-code" label="Code" error={error} liveError>
          {(control) => (
            <Input
              {...control}
              className={inputClass}
              value={typed}
              onChange={(event) => {
                setTyped(event.target.value);
                setError("");
              }}
              placeholder="XXXX-XXXX"
              autoComplete="off"
              autoCapitalize="characters"
              spellCheck={false}
              autoFocus
            />
          )}
        </Field>
        <Button type="submit" className="w-full pointer-coarse:h-11">
          Continue
        </Button>
      </form>
      <p className="text-caption text-muted-foreground">
        Signed in as {me?.display_name}.{" "}
        <button type="button" className="underline underline-offset-2" onClick={logout}>
          Not you? Sign out
        </button>
      </p>
    </Frame>
  );
}

function Decide({ code, onAnother }: { code: string; onAnother: () => void }) {
  const shown = showCode(code);
  const authorization = useQuery({
    queryKey: queryKeys.deviceAuthorization(code),
    queryFn: () => getDeviceAuthorization(code),
    // The answer is a snapshot of something that expires; asking again on
    // every focus would only turn the page under the person reading it.
    retry: false,
    refetchOnWindowFocus: false,
    staleTime: Infinity
  });
  const approve = useMutation({ mutationFn: () => approveDeviceAuthorization(code) });
  const deny = useMutation({ mutationFn: () => denyDeviceAuthorization(code) });
  const deciding = approve.isPending || deny.isPending;
  const refused = approve.error ?? deny.error;

  if (approve.isSuccess) {
    return (
      <Frame title="The CLI is signed in">
        <p className="text-meta">Your terminal picks it up within a few seconds. You can close this tab.</p>
        <p className="text-meta text-muted-foreground">
          To end it, run <code className="font-mono text-foreground">openplan logout</code>. Logging out of the browser leaves it signed in.
        </p>
        <Link to="/" className={buttonClass("outline")}>
          Back to stacks
        </Link>
      </Frame>
    );
  }
  if (deny.isSuccess) {
    return (
      <Frame title="Sign-in denied">
        <p className="text-meta">Nothing was signed in. The terminal that asked has been told no.</p>
        <Link to="/" className={buttonClass("outline")}>
          Back to stacks
        </Link>
      </Frame>
    );
  }
  // The code can stop waiting between the page loading and the button: it
  // expired, or another tab decided it.
  if (classifyQueryError(authorization.error) === 404 || classifyQueryError(refused) === 404) {
    return <NotWaiting code={shown} onAnother={onAnother} />;
  }
  if (authorization.isPending) {
    return (
      <Frame title="Sign in to the openplan CLI">
        <LoadingLine>Looking up {shown}…</LoadingLine>
      </Frame>
    );
  }
  if (authorization.isError) {
    return (
      <Frame title="Sign in to the openplan CLI">
        <LoadError error={authorization.error} onRetry={() => void authorization.refetch()} live>
          {apiErrorMessage(authorization.error, "Couldn't look up that code.")}
        </LoadError>
      </Frame>
    );
  }

  return (
    <Frame title="Sign in to the openplan CLI">
      <p className="text-center font-mono text-title tracking-widest" aria-label={`Code ${shown}`}>
        {shown}
      </p>
      <p className="text-meta text-muted-foreground">Check this matches the code in your terminal.</p>
      <Facts authorization={authorization.data} />
      <p className="text-meta">
        Approve only if you just ran <code className="font-mono">openplan login</code>. Whoever holds this code gets your access.
      </p>
      {refused ? <ErrorLine>{apiErrorMessage(refused, "Couldn't record your answer. Try again.")}</ErrorLine> : null}
      <div className="grid grid-cols-2 gap-2">
        <Button variant="outline" className="pointer-coarse:h-11" disabled={deciding} onClick={() => deny.mutate()}>
          Deny
        </Button>
        <Button className="pointer-coarse:h-11" disabled={deciding} onClick={() => approve.mutate()}>
          Approve sign-in
        </Button>
      </div>
    </Frame>
  );
}

function Facts({ authorization }: { authorization: DeviceAuthorization }) {
  const { me } = useAuth();
  // The session starts when the terminal collects it, seconds from now.
  const until = new Date(Date.now() + authorization.session_absolute_seconds * 1000).toISOString();
  return (
    <DetailList columns={1}>
      <Detail term="Signing in as">{me?.email ? `${me.display_name} (${me.email})` : me?.display_name}</Detail>
      <Detail term="Asked from" mono>
        {authorization.client_name}
      </Detail>
      <Detail term="The CLI stays signed in">
        Until {formatTimestamp(until)}, or {span(authorization.session_idle_seconds)} after its last use
      </Detail>
    </DetailList>
  );
}

function NotWaiting({ code, onAnother }: { code: string; onAnother: () => void }) {
  return (
    <Frame title="That code isn't waiting">
      <p className="text-meta">
        <span className="font-mono wrap-anywhere">{code}</span> has expired, was already used, or was never given out.
      </p>
      <p className="text-meta text-muted-foreground">
        A code lasts 10 minutes and works once. Nothing was signed in. Run <code className="font-mono text-foreground">openplan login</code> again
        for a new one.
      </p>
      <Button variant="outline" className="w-full pointer-coarse:h-11" onClick={onAnother}>
        Enter another code
      </Button>
    </Frame>
  );
}
