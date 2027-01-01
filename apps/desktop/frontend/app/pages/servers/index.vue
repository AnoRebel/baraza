<script setup lang="ts">
import { ScanQrCode } from "lucide-vue-next";

import { Button } from "#layers/ui/app/components/ui/button";
import { Input } from "#layers/ui/app/components/ui/input";
import * as Api from "#bindings/api";

const { $t, $ts, $localeRoute: localeRoute } = useI18n();

/**
 * Choosing which server to talk to.
 *
 * The first thing somebody meets, and the one screen the web client has no use
 * for: a browser is already at a server, and this application is installed once
 * and pointed wherever its owner belongs.
 */
useHead({ title: () => $ts("nav.servers") });

const { servers, loading, refresh, add, use, forget } = useServers();

const typed = ref("");
// Somebody's code has the address in it, and leads further than the list.
const scanning = ref(false);
const refusal = ref("");
/** What can be added instead: one that did not say what it is, or the one it leads to. */
const offer = ref<{ label: string; address: string; anyway: boolean } | null>(null);
// The offer is for what was typed, and not for the next address.
watch(typed, () => {
  refusal.value = "";
  offer.value = null;
});

const { unfinished } = useUnfinished();
let left = false;
onBeforeRouteLeave(() => {
  left = true;
});

/*
 * Where this machine can keep a session, which somebody needs to know before
 * signing in rather than after wondering why they are asked every time.
 */
const storage = ref("");
const storageAdvice = ref("");

onMounted(async () => {
  await refresh();

  storage.value = await Api.Service.CredentialStorage();
  if (storage.value === "none") {
    storageAdvice.value = await Api.Service.CredentialAdvice();
  }
});

/*
 * The server somebody is removing, held until they confirm.
 *
 * Removing takes the stored session with it, so the next launch needs a
 * password — and the button sits beside "Switch to" in a list, where a
 * misplaced press is easy.
 */
const removing = ref<KnownServer | null>(null);

async function confirmRemoval() {
  const server = removing.value;
  if (!server) return;

  removing.value = null;
  await forget(server.url);
}

const hostOf = (address: string) =>
  URL.parse(address.includes("://") ? address : `https://${address}`)?.host ?? address;

async function addServer(address = typed.value.trim(), anyway = false) {
  refusal.value = "";
  offer.value = null;
  // Whoever presses this is here: the page may have been nearly left.
  left = false;

  const failure = await add(address, {
    anyway,
    held: () => (left ? "stopped" : unfinished().length ? "busy" : undefined),
  });
  if (failure) {
    const { reason, to } = failure;
    const host = hostOf(address);
    // What there is to add: the one it leads to, where it leads to another.
    const other = to ? hostOf(to) : host;
    if (reason === "refused") refusal.value = failure.message;
    else if (reason !== "stopped" && reason !== "leads")
      refusal.value = $ts(`scan.${reason}`, { host: other });
    if (to) refusal.value = `${$ts("scan.leadsTo", { host, other })} ${refusal.value}`.trim();
    if (reason === "unsure")
      offer.value = { label: $ts("scan.addAnyway"), address: to || address, anyway: true };
    if (reason === "leads" && to)
      offer.value = { label: $ts("scan.add", { host: other }), address: to, anyway: false };
    // The field was shut meanwhile, and the button that was pressed may be gone.
    await nextTick();
    if (document.activeElement === document.body) document.getElementById("address")?.focus();
    return;
  }

  typed.value = "";

  // A server was chosen, so the next thing is signing in to it. Something
  // answered there, and whoever chose one that did not say what it is was told.
  await navigateTo(localeRoute({ name: "signin" }));
}

/** Switches to a server already added, then goes on to sign in to it. */
async function useAndSignIn(url: string) {
  await use(url);
  await navigateTo(localeRoute({ name: "signin" }));
}
</script>

<template>
  <main class="mx-auto grid min-h-dvh max-w-lg place-items-center p-8">
    <div class="w-full">
      <h1 class="text-lg font-semibold">{{ $t("desktop.servers.yours") }}</h1>
      <p class="mt-1 text-sm text-muted-foreground">
        {{ $t("desktop.servers.hint") }}
      </p>

      <form class="mt-6 flex gap-2" @submit.prevent="addServer()">
        <label class="sr-only" for="address">{{ $t("desktop.servers.address") }}</label>
        <Input
          id="address"
          v-model="typed"
          class="flex-1"
          placeholder="baraza.example.com"
          autocomplete="off"
          :label="$ts('desktop.servers.address')"
          :invalid="Boolean(refusal)"
          :described-by="refusal ? 'refusal' : undefined"
          :disabled="loading"
        />
        <Button type="submit" :disabled="loading || !typed.trim()">
          {{ loading ? $t("desktop.checking") : $t("auth.add") }}
        </Button>
      </form>

      <Button variant="outline" class="mt-3 h-11 w-full" @click="scanning = true">
        <ScanQrCode class="size-4" aria-hidden="true" />
        {{ $t("scan.title") }}
      </Button>

      <!-- Why not: nothing answered, or what did may not be a baraza. An address
           that is not used at all is refused in the application's own words. -->
      <p
        v-if="refusal"
        id="refusal"
        role="alert"
        class="mt-2 text-xs wrap-anywhere text-destructive"
      >
        {{ refusal }}
      </p>
      <Button
        v-if="offer"
        variant="outline"
        class="mt-3 h-auto min-h-11 w-full py-2 whitespace-normal wrap-anywhere"
        :disabled="loading"
        @click="addServer(offer.address, offer.anyway)"
      >
        {{ offer.label }}
      </Button>

      <!-- Said before signing in, not after. Somebody who is not going to be
           remembered should know that while choosing, and be told what would
           change it — a machine that cannot keep a session is a working
           application, not a broken one. -->
      <section
        v-if="storageAdvice"
        class="mt-6 rounded-lg border border-warning/40 bg-warning/10 p-3"
      >
        <h2 class="text-xs font-semibold">{{ $t("desktop.servers.signInEachTime") }}</h2>
        <p class="mt-1 text-xs whitespace-pre-line text-muted-foreground">{{ storageAdvice }}</p>
      </section>

      <ul v-if="servers.length" class="mt-6 space-y-1">
        <li
          v-for="server in servers"
          :key="server.url"
          class="flex flex-wrap items-center gap-2 rounded-lg border border-border bg-surface px-3 py-2"
        >
          <!-- Whole: its end says whose it is. -->
          <span dir="ltr" class="min-w-40 flex-1 text-sm wrap-anywhere">{{ server.url }}</span>

          <NuxtLink
            v-if="server.current"
            :to="localeRoute({ name: 'signin' })"
            class="btn btn-primary shrink-0 text-xs"
          >
            {{ $t("auth.signIn") }}
          </NuxtLink>
          <Button
            v-else
            variant="outline"
            size="small"
            class="shrink-0"
            @click="useAndSignIn(server.url)"
          >
            {{ $t("auth.signIn") }}
          </Button>

          <!-- Removing a server takes its session with it, which is said here
               rather than only in the code: somebody expecting to stay signed
               in would be surprised, and on a shared machine that matters. -->
          <Button
            variant="danger"
            size="small"
            class="shrink-0"
            :label="$ts('desktop.servers.removeNamed', { url: server.url })"
            @click="removing = server"
          >
            {{ $t("action.remove") }}
          </Button>
        </li>
      </ul>

      <p v-else class="mt-6 text-xs text-muted-foreground">{{ $t("desktop.servers.none") }}</p>
    </div>

    <LazyScanDialog v-if="scanning" @close="scanning = false" />

    <ConfirmDialog
      v-if="removing"
      :title="$ts('desktop.servers.removeTitle')"
      :detail="$ts('desktop.servers.removeDetail', { url: removing.url })"
      :confirm-label="$ts('action.remove')"
      @cancel="removing = null"
      @confirm="confirmRemoval"
    />
  </main>
</template>
