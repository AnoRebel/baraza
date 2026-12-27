<script setup lang="ts">
import { Globe, Lock, MailX } from "lucide-vue-next";

import type { InvitationView } from "@baraza/types";
import { isApiError } from "@baraza/types";
import { Button } from "#layers/ui/app/components/ui/button";
import { Spinner } from "#layers/ui/app/components/ui/spinner";

/**
 * Where an invitation's link opens.
 *
 * Signed out, it names only the baraza: the channel is for whoever the
 * invitation turns out to be for. Signed in, it says who sent it and which
 * channel it leads to, and joins when somebody presses Join, never by itself.
 */

// No sign-in requirement: somebody without an account is who invitations are for.
definePageMeta({ layout: "auth" });

const { look, redeem } = useInvitations();
const { user, ready, refresh } = useAuth();
const { info, load } = useServerInfo();
const route = useRoute();
const router = useRouter();
const { $t, $ts, $localeRoute: localeRoute } = useI18n();

const secret = String(route.params.secret);
const baraza = computed(() => info.value?.branding?.name || info.value?.name || $ts("app.name"));
// The baraza alone, here and in what other apps preview: a title is kept in
// the browser's history and read over shoulders.
useHead({ title: () => $ts("invitation.title", { baraza: baraza.value }) });

// A guest of a call has no account here yet, whatever their session says.
const signedIn = computed(() => Boolean(user.value && !user.value.guest));
// The page alone, without whatever the link was given on its way here.
const back = { next: `/invite/${encodeURIComponent(secret)}` };

const invitation = ref<InvitationView | null>(null);
const unusable = ref(false);
/** Something other than the invitation went wrong, and trying again may help. */
const problem = ref<string | null>(null);
const working = ref(false);

/** Into the channel, or the baraza where the invitation is for all of it. */
function enter(view: InvitationView) {
  return router.replace(
    localeRoute(view.room ? { name: "rooms-id", params: { id: view.room.id } } : { name: "index" }),
  );
}

async function ask(question: typeof look) {
  problem.value = null;
  working.value = true;
  try {
    const answer = await question(secret);
    if (answer.member) await enter(answer);
    else invitation.value = answer;
  } catch (cause) {
    if (isApiError(cause) && cause.code === "not-found") unusable.value = true;
    else if (isApiError(cause) && cause.code === "rate-limited")
      problem.value = $ts("error.rateLimited");
    else problem.value = isApiError(cause) ? cause.message : $ts("error.couldNotReach");
  } finally {
    working.value = false;
  }
}

await Promise.all([load(), ready.value ? undefined : refresh()]);
if (signedIn.value) await ask(look);
</script>

<template>
  <div>
    <template v-if="unusable">
      <div role="alert" class="flex items-start gap-3">
        <MailX class="mt-0.5 size-5 shrink-0 text-muted-foreground" aria-hidden="true" />
        <h1 class="text-base font-semibold">{{ $t("invitation.unusable") }}</h1>
      </div>
      <NuxtLink :to="localeRoute({ name: 'index' })" class="btn btn-outline mt-6 h-11 w-full">
        {{ $t("invitation.goToBaraza", { baraza }) }}
      </NuxtLink>
    </template>

    <template v-else>
      <h1 class="text-xl font-semibold text-balance">
        {{ $t("invitation.title", { baraza }) }}
      </h1>

      <template v-if="!signedIn">
        <p class="mt-1 text-sm text-muted-foreground">
          {{
            info?.registration === "closed" ? $t("invitation.closed") : $t("invitation.signedOut")
          }}
        </p>
        <div class="mt-6 space-y-3">
          <NuxtLink
            v-if="info?.registration !== 'closed'"
            :to="localeRoute({ name: 'register', query: back })"
            class="btn btn-primary h-11 w-full"
          >
            {{ $t("auth.createAnAccount") }}
          </NuxtLink>
          <NuxtLink
            :to="localeRoute({ name: 'signin', query: back })"
            class="btn btn-outline h-11 w-full"
          >
            {{ $t("auth.signIn") }}
          </NuxtLink>
        </div>
      </template>

      <template v-else>
        <template v-if="invitation?.room">
          <p class="mt-1 text-sm text-muted-foreground">
            {{ $t("invitation.from", { from: invitation.from }) }}
          </p>
          <div class="mt-6 flex items-center gap-3 rounded-lg border p-4">
            <component
              :is="invitation.room.private ? Lock : Globe"
              class="size-5 shrink-0 text-muted-foreground"
              aria-hidden="true"
            />
            <div class="min-w-0">
              <p class="font-medium break-words">{{ invitation.room.name }}</p>
              <p class="text-xs text-muted-foreground">
                {{
                  invitation.room.private
                    ? $t("invitation.privateChannel")
                    : $t("invitation.publicChannel")
                }}
              </p>
            </div>
          </div>
        </template>

        <p v-if="problem" role="alert" class="mt-4 text-sm text-destructive">{{ problem }}</p>

        <Button
          v-if="invitation || problem"
          class="mt-6 h-11 w-full"
          :disabled="working"
          @click="ask(invitation ? redeem : look)"
        >
          <Spinner v-if="working" size="sm" />
          {{ invitation ? $t("action.join") : $t("action.retry") }}
        </Button>
      </template>
    </template>
  </div>
</template>
