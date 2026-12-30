<script setup lang="ts">
import { UserRoundX } from "lucide-vue-next";

import type { PersonHit } from "@baraza/types";
import { isApiError } from "@baraza/types";
import { Avatar } from "#layers/ui/app/components/ui/avatar";
import { Button } from "#layers/ui/app/components/ui/button";
import { Spinner } from "#layers/ui/app/components/ui/spinner";
import { nameOf } from "#layers/ui/app/lib/names";

/**
 * Where a person's code leads: who they are, and Message.
 *
 * Signed out, it names only the baraza and asks the server nothing about the
 * name, so it is the same page whether or not there is anybody of that name.
 */

// No sign-in requirement: a code is scanned by whoever has a camera.
definePageMeta({ layout: "auth" });

const api = useApi();
const rooms = useRooms();
const avatars = useAvatars();
const { user, ready, refresh } = useAuth();
const { info, load } = useServerInfo();
const route = useRoute();
const router = useRouter();
const { $t, $ts, $localeRoute: localeRoute } = useI18n();

const path = `/u/${encodeURIComponent(String(route.params.username))}`;
const baraza = computed(() => info.value?.branding?.name || info.value?.name || $ts("app.name"));

// A guest of a call has no account here yet, whatever their session says.
const signedIn = computed(() => Boolean(user.value && !user.value.guest));

const person = ref<PersonHit | null>(null);
const nobody = ref(false);
const problem = ref<string | null>(null);
const working = ref(false);
const showingCode = ref(false);
const own = computed(() => person.value?.id === user.value?.id);
useHead({ title: () => (person.value ? nameOf(person.value) : baraza.value) });

/** Does something once at a time, and says what went wrong with it. */
async function attempt(what: () => Promise<unknown>, refused: (cause: unknown) => string | null) {
  problem.value = null;
  working.value = true;
  try {
    await what();
  } catch (cause) {
    problem.value =
      isApiError(cause) && cause.code === "rate-limited"
        ? $ts("error.rateLimited")
        : refused(cause);
  } finally {
    working.value = false;
  }
}

const find = () =>
  attempt(
    async () => (person.value = await api.get<PersonHit>(`/api/people/${path.slice(3)}`)),
    (cause) => {
      nobody.value = isApiError(cause) && cause.code === "not-found";
      return nobody.value ? null : $ts("error.couldNotReach");
    },
  );

const message = () =>
  attempt(
    async () => {
      const room = await rooms.openDirect([person.value!.id]);
      await router.push(localeRoute({ name: "rooms-id", params: { id: room.id } }));
    },
    // Why somebody cannot be messaged is theirs to know: the server does not
    // say, and neither does this.
    (cause) =>
      isApiError(cause) && cause.code === "forbidden"
        ? $ts("newMessage.cannotOpen")
        : $ts("newMessage.couldNotOpen"),
  );

await Promise.all([load(), ready.value ? undefined : refresh()]);
if (signedIn.value) {
  void avatars.load();
  await find();
}
</script>

<template>
  <div>
    <template v-if="!signedIn">
      <h1 class="text-xl font-semibold text-balance">{{ baraza }}</h1>
      <p class="mt-1 text-sm text-muted-foreground">{{ $t("code.signedOut") }}</p>
      <NuxtLink
        :to="localeRoute({ name: 'signin', query: { next: path } })"
        class="btn btn-primary mt-6 h-11 w-full"
      >
        {{ $t("auth.signIn") }}
      </NuxtLink>
    </template>

    <template v-else>
      <div v-if="person" class="flex items-center gap-4">
        <Avatar :address="person.address" :name="nameOf(person)" class="size-16 text-xl" />
        <div class="min-w-0">
          <h1 dir="auto" class="text-xl font-semibold wrap-anywhere">{{ nameOf(person) }}</h1>
          <p class="text-sm break-all text-muted-foreground">@{{ person.username }}</p>
        </div>
      </div>
      <div v-else-if="nobody" role="alert" class="flex items-start gap-3">
        <UserRoundX class="mt-0.5 size-5 shrink-0 text-muted-foreground" aria-hidden="true" />
        <h1 class="text-base font-semibold">{{ $t("code.nobody") }}</h1>
      </div>
      <h1 v-else class="text-xl font-semibold text-balance">{{ baraza }}</h1>

      <p v-if="problem" role="alert" class="mt-4 text-sm text-destructive">{{ problem }}</p>

      <div class="mt-6 space-y-3">
        <Button v-if="person && !own" class="h-11 w-full" :disabled="working" @click="message">
          <Spinner v-if="working" size="sm" />
          {{ $t("code.message") }}
        </Button>
        <Button
          v-else-if="person && info?.canonicalAddress"
          class="h-11 w-full"
          @click="showingCode = true"
        >
          {{ $t("code.myCode") }}
        </Button>
        <Button v-else-if="problem" class="h-11 w-full" :disabled="working" @click="find">
          <Spinner v-if="working" size="sm" />
          {{ $t("action.retry") }}
        </Button>
        <NuxtLink :to="localeRoute({ name: 'index' })" class="btn btn-outline h-11 w-full">
          {{ $t("invitation.goToBaraza", { baraza }) }}
        </NuxtLink>
      </div>
      <LazyMyCode v-if="showingCode" v-model:open="showingCode" />
    </template>
  </div>
</template>
