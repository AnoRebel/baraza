<script setup lang="ts">
import { useForm } from "@tanstack/vue-form";
import type { AnyFieldApi } from "@tanstack/vue-form";
import * as v from "valibot";

import type { OAuthResult, SecondFactorRequired } from "@baraza/types";
import { isApiError, needsSecondFactor } from "@baraza/types";
import { Button } from "#layers/ui/app/components/ui/button";
import { Checkbox } from "#layers/ui/app/components/ui/checkbox";
import { Field } from "#layers/ui/app/components/ui/field";
import { Input } from "#layers/ui/app/components/ui/input";
import { Spinner } from "#layers/ui/app/components/ui/spinner";
import { returnAddress } from "#layers/ui/app/lib/return-address";
import * as Api from "#bindings/api";

/**
 * Signing in to the chosen server.
 *
 * The form and what it does are the web client's, over the same shared useAuth
 * — the request goes through the desktop transport, and the session lands in
 * the Go client's jar rather than a browser's cookie store. What the desktop
 * adds is the offer to be remembered: the web leaves a session cookie the
 * browser keeps, and the desktop has no browser to keep one, so staying signed
 * in between launches means putting it in the operating system's keychain —
 * which is a choice, made here, not a default.
 *
 * Go keeps the session, and takes it away again. What this page has to say is
 * what somebody chose, as they choose it: that holds for every way of signing in.
 */

definePageMeta({ layout: "auth" });

const { signIn, signedIn, refresh, setupStatus } = useAuth();
const router = useRouter();
const { $t, $ts, $localeRoute: localeRoute } = useI18n();
useHead({ title: $ts("auth.signIn") });

const server = ref("");
const remember = ref(false);
const error = ref<string | null>(null);
const submitting = ref(false);
// Whether somebody is still signed in here is being looked at. There is no form
// to send meanwhile.
const looking = ref(true);
const askingPasskey = ref(false);

const { begin, finish } = useOAuth();
const { available: recoveryAvailable } = useRecovery();

/*
 * Signing in through a provider, which works differently here.
 *
 * The web navigates to the provider and the callback brings the same browser
 * back. This client has no browser to send: it hands the URL to the system one,
 * where the address bar shows whose page is asking for the password, and stays
 * where it is. The callback then resolves somewhere this window cannot see.
 *
 * What it holds is the state the server issued, which is enough to collect the
 * outcome of its own sign-in afterwards — so it asks, at intervals, until the
 * answer arrives or the sign-in expires.
 */
// A sign-in that stopped short of a session, as on the web.
const awaitingSecondFactor = ref<SecondFactorRequired | null>(null);

// Asking for a way back in. The link itself lands in a browser, not here.
const askingForRecovery = ref(false);

const openingProvider = ref<string | null>(null);
const waitingForProvider = ref(false);
const returned = ref<OAuthResult | null>(null);
const returnedState = ref("");

/*
 * How often to ask, and for how long.
 *
 * Every two seconds is prompt enough that somebody returning to this window
 * finds it already signed in, and rare enough to be nothing. The sign-in itself
 * expires after ten minutes at the server, so asking past that would be asking
 * about something that no longer exists.
 */
const askInterval = 2000;
const giveUpAfter = 10 * 60 * 1000;

/*
 * Where they were trying to reach before any of this started: the sign-in
 * gate sends them here with it, and the web client returns them to it. The
 * desktop's did not, so a link opened while signed out ended on the
 * conversations list instead.
 */
function intendedNext(): string | undefined {
  return returnAddress(router.currentRoute.value.query.next);
}

async function chooseProvider(provider: string) {
  error.value = null;
  openingProvider.value = provider;

  try {
    const start = await begin(provider, intendedNext());
    await Api.Service.OpenSignIn(start.url);
    openingProvider.value = null;
    await waitForProvider(start.state);
  } catch (cause) {
    openingProvider.value = null;
    waitingForProvider.value = false;
    const refusal = invitationRefusal(cause);
    if (refusal) error.value = $ts(refusal);
    else
      error.value = isApiError(cause) ? cause.message : $ts("desktop.signin.couldNotOpenBrowser");
  }
}

/** Ask for the outcome of this sign-in until there is one. */
async function waitForProvider(state: string) {
  waitingForProvider.value = true;
  const until = Date.now() + giveUpAfter;

  while (waitingForProvider.value && Date.now() < until) {
    const result = await finish({ state });

    if (result.status === "waiting") {
      await new Promise((resolve) => setTimeout(resolve, askInterval));
      continue;
    }

    waitingForProvider.value = false;

    if (result.status === "signed-in" || result.status === "linked") {
      await signedInThroughProvider(result);
      return;
    }

    // A question, or a way it did not happen. Either way it is shown here.
    returnedState.value = state;
    returned.value = result;
    return;
  }

  waitingForProvider.value = false;
}

/** Somebody finished a sign-in that owed a second factor. */
async function signedInWithSecondFactor() {
  awaitingSecondFactor.value = null;
  await router.push(intendedNext() || localeRoute({ name: "index" }));
}

/** Somebody signed in with a passkey, which is already a session. */
async function signedInWithPasskey() {
  await refresh();
  await router.push(intendedNext() || localeRoute({ name: "index" }));
}

/** Somebody signed in through a provider, one way or another. */
async function signedInThroughProvider(result: OAuthResult) {
  returned.value = null;
  await refresh();
  await router.push(result.redirectTo || intendedNext() || localeRoute({ name: "index" }));
}

let left = false;
// Nothing is waited for once this screen is gone.
onBeforeUnmount(() => {
  left = true;
  waitingForProvider.value = false;
});

/*
 * What a sign-in needs before it is worth sending.
 *
 * Valibot rather than a hand-written check, so the rule is stated once and the
 * message beside the field is the same string the rule carries. The server
 * decides whether the credentials are right; this only decides whether there is
 * anything to ask about.
 */
const credentials = v.object({
  username: v.pipe(v.string(), v.trim(), v.minLength(1, $ts("auth.usernameGoesHere"))),
  password: v.pipe(v.string(), v.minLength(1, $ts("auth.passwordGoesHere"))),
});

/** The first thing wrong with a field, once somebody has touched it. */
function firstError(field: AnyFieldApi): string | undefined {
  if (!field.state.meta.isTouched) return undefined;
  const [issue] = field.state.meta.errors;
  if (!issue) return undefined;
  return typeof issue === "string" ? issue : (issue as { message?: string }).message;
}

// Whether this machine has anywhere safe to keep a session. Without a keychain
// the offer would be a checkbox that silently does nothing, so it is not shown;
// the servers screen already explains why signing in each time is what happens
// here.
const keychain = ref(false);

/** Somebody ticks the box, or no longer. */
function chooseToStay(keep: boolean) {
  remember.value = keep;
  void Api.Service.KeepSignedIn(keep).catch(() => {});
}

/** Goes on as whoever has a session here, if the server agrees. */
async function goIn(who: string): Promise<boolean> {
  await refresh(who);
  if (!signedIn.value || left) return false;
  await router.push(intendedNext() || localeRoute({ name: "index" }));
  return true;
}

/** Fills in who was last kept signed in here, and what they chose. */
async function recall() {
  const last = await Api.Service.Recall();
  remember.value ||= last.keep;
  if (last.username && !form.getFieldValue("username")) {
    form.setFieldValue("username", last.username);
  }
}

/** Whether somebody has begun to sign in, in any of the ways there are. */
function signingIn(): boolean {
  return Boolean(
    submitting.value ||
    askingPasskey.value ||
    openingProvider.value ||
    waitingForProvider.value ||
    returned.value ||
    awaitingSecondFactor.value ||
    askingForRecovery.value ||
    form.getFieldValue("password"),
  );
}

/*
 * A keychain that is locked asks for its password, which may take somebody a
 * while. They can sign in here meanwhile; if they unlock it before they have
 * begun, they are signed in without it.
 */
async function waitForKeychain() {
  const here = await Api.Service.SessionHere(true);
  if (left || signingIn()) return;
  if (!here.held) return recall();
  looking.value = true;
  try {
    await goIn(here.who);
  } finally {
    looking.value = false;
  }
}

onMounted(async () => {
  try {
    const current = await Api.Service.CurrentServer();
    if (!current) {
      // No server chosen yet — that screen comes first.
      await router.replace(localeRoute({ name: "servers" }));
      return;
    }
    server.value = current;

    const here = await Api.Service.SessionHere(false);
    if (here.held && (await goIn(here.who))) return;
    looking.value = false;

    // None of these is waited for: the form works without them.
    void recall().catch(() => {});
    if (!here.held) void waitForKeychain().catch(() => {});
    void Api.Service.CredentialStorage()
      .then((kind) => (keychain.value = kind !== "none"))
      .catch(() => {});

    /*
     * A server with no accounts yet cannot be signed in to, so its first
     * visitor sets it up instead — as on the web. Unknown is not an error
     * here: the form is shown, and signing in reports the problem against
     * something the person actually did. Asked last, as it may take its time.
     */
    try {
      if ((await setupStatus()).setupRequired) {
        await router.replace(localeRoute({ name: "setup" }));
        return;
      }
    } catch {
      // Unreachable or unanswerable; the form stays.
    }
  } catch (cause) {
    error.value = $ts("desktop.signin.startupError", {
      message: String((cause as Error)?.message ?? cause),
    });
  } finally {
    looking.value = false;
  }
});

/*
 * The form itself, which owns what was typed and when it is valid.
 *
 * The submit below is the same sign-in with the same messages. It does not hold
 * the two fields in refs of its own or decide by hand whether they are filled in.
 */
const form = useForm({
  defaultValues: { username: "", password: "" },
  validators: { onSubmit: credentials },
  async onSubmit({ value }) {
    error.value = null;
    submitting.value = true;

    try {
      const outcome = await signIn({ username: value.username, password: value.password });

      if (needsSecondFactor(outcome)) {
        awaitingSecondFactor.value = outcome;
        return;
      }

      await router.push(intendedNext() || localeRoute({ name: "index" }));
    } catch (cause) {
      if (isApiError(cause) && cause.code === "rate-limited") {
        const wait = cause.retryAfterSeconds;
        error.value = wait
          ? $ts("auth.tooManyAttemptsMinutes", { count: Math.ceil(wait / 60) })
          : $ts("auth.tooManyAttempts");
      } else if (isApiError(cause)) {
        error.value = cause.message;
      } else {
        error.value = $ts("error.couldNotReach");
      }
    } finally {
      submitting.value = false;
    }
  },
});
</script>

<template>
  <div>
    <!-- Returning from a provider with a question to answer. The sign-in form
         is not shown underneath it: there is one thing to do here. -->
    <SignInProviderReturn
      v-if="returned"
      :state="returnedState"
      :result="returned"
      @done="signedInThroughProvider"
      @cancel="returned = null"
    />

    <RecoveryRequest v-else-if="askingForRecovery" @cancel="askingForRecovery = false" />

    <SecondFactorPrompt
      v-else-if="awaitingSecondFactor"
      :pending="awaitingSecondFactor"
      @done="signedInWithSecondFactor"
      @cancel="awaitingSecondFactor = null"
    />

    <div v-else-if="looking" class="grid min-h-40 place-items-center" role="status">
      <Spinner />
      <span class="sr-only">{{ $t("auth.signingIn") }}</span>
    </div>

    <div v-else>
      <!-- Draws nothing where either side cannot do it. On the desktop the
           authenticator prompt is the operating system's, which is the one
           place this client does not have to be a browser to be trusted. -->
      <SignInWithPasskey v-model:busy="askingPasskey" @done="signedInWithPasskey" />

      <div class="mb-6 text-center">
        <h2 class="text-base font-semibold">{{ $t("auth.signIn") }}</h2>
        <p v-if="server" class="mt-1 truncate text-xs text-muted-foreground">{{ server }}</p>
      </div>

      <form class="space-y-4" @submit.prevent="form.handleSubmit()">
        <p
          v-if="error"
          class="rounded-md bg-destructive/10 px-3 py-2 text-sm text-destructive"
          role="alert"
        >
          {{ error }}
        </p>

        <form.Field name="username">
          <template #default="{ field }">
            <Field :label="$ts('auth.usernameOrEmail')" :error="firstError(field)" required>
              <template #default="{ id, invalid, describedBy }">
                <Input
                  :id="id"
                  :model-value="field.state.value"
                  autofocus
                  autocomplete="username"
                  :invalid="invalid"
                  :described-by="describedBy"
                  @update:model-value="field.handleChange($event)"
                  @blur="field.handleBlur"
                />
              </template>
            </Field>
          </template>
        </form.Field>

        <form.Field name="password">
          <template #default="{ field }">
            <Field :label="$ts('auth.password')" :error="firstError(field)" required>
              <template #default="{ id, invalid, describedBy }">
                <Input
                  :id="id"
                  type="password"
                  :model-value="field.state.value"
                  autocomplete="current-password"
                  :invalid="invalid"
                  :described-by="describedBy"
                  @update:model-value="field.handleChange($event)"
                  @blur="field.handleBlur"
                />
              </template>
            </Field>
          </template>
        </form.Field>

        <!-- The label wraps its control, which is how HTML associates the
             two. The rule cannot see the input inside <Checkbox>. -->
        <!-- eslint-disable-next-line vuejs-accessibility/label-has-for -->
        <label v-if="keychain" class="flex cursor-pointer items-center gap-2">
          <Checkbox :model-value="remember" @update:model-value="chooseToStay($event === true)" />
          <span class="text-sm">{{ $t("desktop.signin.keepSignedIn") }}</span>
        </label>

        <Button type="submit" class="h-9 w-full" :disabled="submitting">
          {{ submitting ? $t("auth.signingIn") : $t("auth.signIn") }}
        </Button>
      </form>

      <!-- Draws nothing when the server offers no providers. -->
      <SignInProviders :busy="openingProvider" @choose="chooseProvider" />

      <!-- The browser is open somewhere else, and this window is waiting for
           it. Said plainly, because a window that looks idle while something is
           happening reads as a window that did nothing. -->
      <p
        v-if="waitingForProvider"
        class="mt-4 flex items-center justify-center gap-2 text-xs text-muted-foreground"
        role="status"
      >
        <Spinner size="sm" />
        {{ $t("desktop.signin.waitingForBrowser") }}
      </p>

      <!-- The mail carries a link to the server's own page, which opens in a
           browser. This client then signs in with the new password like any
           other, so nothing here has to receive it. -->
      <p v-if="recoveryAvailable" class="mt-4 text-center text-xs">
        <button
          type="button"
          class="font-medium text-muted-foreground hover:text-foreground hover:underline"
          @click="askingForRecovery = true"
        >
          {{ $t("auth.forgottenPassword") }}
        </button>
      </p>

      <p class="mt-6 text-center text-xs text-muted-foreground">
        {{ $t("auth.noAccountYet") }}
        <NuxtLink
          :to="
            localeRoute({ name: 'register', query: intendedNext() ? { next: intendedNext() } : {} })
          "
          class="font-medium text-primary hover:underline"
        >
          {{ $t("auth.createOne") }}
        </NuxtLink>
      </p>

      <p class="mt-2 text-center text-xs text-muted-foreground">
        {{ $t("desktop.signin.differentServer") }}
        <NuxtLink
          :to="localeRoute({ name: 'servers' })"
          class="font-medium text-primary hover:underline"
        >
          {{ $t("desktop.signin.chooseOne") }}
        </NuxtLink>
      </p>
    </div>
  </div>
</template>
