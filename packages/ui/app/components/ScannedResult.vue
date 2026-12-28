<script setup lang="ts">
import type { ConnectedServer, PersonHit, Room } from "@baraza/types";

import { Button } from "#layers/ui/app/components/ui/button";
import { Spinner } from "#layers/ui/app/components/ui/spinner";
import { Textarea } from "#layers/ui/app/components/ui/textarea";
import { nameOf } from "#layers/ui/app/lib/names";
import type { Scanned } from "#layers/ui/app/lib/scanned";

/**
 * What a code turned out to hold, and the one button that goes there.
 *
 * Nothing is opened before it is pressed, and only this baraza is asked
 * anything: what a person or a channel here is called. An invitation is not
 * looked at even here, since its page does that.
 */
const props = defineProps<{ found: Scanned }>();
const emit = defineEmits<{ close: []; again: [] }>();

const { $ts } = useI18n();
const api = useApi();
const rooms = useRooms();
const router = useRouter();
const { user } = useAuth();
const { info } = useServerInfo();
const other = useOtherBaraza();
const base = useMediaBase();
const { found } = props;

const hostOf = (address: string) =>
  URL.parse(address.includes("://") ? address : `https://${address}`)?.host;
/** Whether it is the baraza in use, by any address that one goes by. */
const here =
  found.kind !== "other" &&
  [info.value?.canonicalAddress, base || (other ? "" : window.location.origin)].some(
    (address) => address && hostOf(address) === found.host,
  );

const person = ref<PersonHit | null>(null);
const room = ref<Room | null>(null);
/** Whether this baraza is connected to the one it is on. */
const connected = ref(false);
/** Whether it is on the list the desktop application keeps. */
const known = ref(false);
const ready = ref(false);

async function lookUp() {
  if (found.kind === "other") return;
  const failed = () => null;
  const { host, url } = found;
  if (!here) known.value = (await other?.known(url)) ?? false;
  if (!user.value) return;

  if (!here && (found.kind === "channel" || found.kind === "baraza")) {
    const servers = await api
      .get<ConnectedServer[] | null>("/api/federation/servers")
      .catch(failed);
    connected.value = Boolean(servers?.some(({ domain }) => hostOf(domain) === host));
  }
  if (here && found.kind === "person")
    person.value = await api
      .get<PersonHit>(`/api/people/${encodeURIComponent(found.username)}`)
      .catch(failed);
  // One on a connected baraza is here too, once somebody here is in it.
  if (found.kind === "channel" && (here || connected.value))
    room.value = await rooms.get(found.roomId).catch(failed);
}
// A name is worth a moment. Without it the button still leads to the same page.
void Promise.race([lookUp(), new Promise((resolve) => setTimeout(resolve, 4000))])
  .catch(() => {})
  .finally(() => (ready.value = true));

interface Shown {
  title: string;
  detail?: string;
  /** Shown as it is written, and never as a link. */
  text?: string;
  button?: string;
  /** A page of this baraza. Without one, the button leads to the other. */
  page?: string;
}

const shown = computed<Shown>(() => {
  if (found.kind === "other") return { title: $ts("scan.notOurs"), text: found.text };
  const { kind, host, url } = found;
  const outward =
    other && !known.value ? $ts("scan.add", { host }) : $ts("scan.openNamed", { name: host });
  const page = here ? new URL(url).pathname : undefined;
  // The desktop application may have none in use yet.
  const elsewhere = info.value ? $ts("scan.elsewhere") : undefined;

  if (kind === "person") {
    const name = person.value ? nameOf(person.value) : found.username;
    if (!here)
      return {
        title: $ts("scan.personElsewhere", { name, host }),
        detail: $ts("scan.personElsewhereHint"),
        button: outward,
      };
    if (user.value?.username.toLowerCase() === found.username.toLowerCase())
      return { title: $ts("scan.ownCode") };
    return {
      title: name,
      detail: `@${found.username}`,
      button: $ts("scan.message", { name }),
      page,
    };
  }

  if (kind === "channel") {
    if (room.value) {
      const { name, member, visibility } = room.value;
      return {
        title: name,
        detail: here
          ? $ts(visibility === "private" ? "invitation.privateChannel" : "invitation.publicChannel")
          : $ts("scan.channelElsewhere", { host }),
        button: $ts(member ? "scan.openNamed" : "scan.join", { name }),
        page: `/rooms/${found.roomId}`,
      };
    }
    if (here) return { title: $ts("scan.aChannel"), button: $ts("scan.openChannel"), page };
    const title = $ts("scan.channelElsewhere", { host });
    return connected.value
      ? {
          title,
          detail: $ts("scan.connected"),
          button: $ts("scan.seeChannels", { host }),
          page: `/servers/${encodeURIComponent(host)}`,
        }
      : { title, detail: elsewhere, button: outward };
  }

  if (kind === "invitation") {
    const baraza = info.value?.branding?.name || info.value?.name || host;
    return here
      ? { title: $ts("invitation.title", { baraza }), button: $ts("scan.openInvitation"), page }
      : {
          title: $ts("invitation.title", { baraza: host }),
          detail: elsewhere,
          button: outward,
        };
  }

  if (here)
    return {
      title: host,
      detail: $ts("scan.usingIt"),
      button: $ts("invitation.goToBaraza", { baraza: host }),
      page,
    };
  if (known.value || connected.value) return { title: host, detail: elsewhere, button: outward };
  // Only the desktop application can ask whether it is one, and it does on adding it.
  return other
    ? { title: host, detail: $ts("scan.addHint"), button: outward }
    : { title: $ts("scan.address"), detail: $ts("scan.addressHint"), text: url };
});

/** With what would turn the text round, or hide part of it, made plain to see. */
const plainly = (text: string) => text.replace(/\p{Cf}/gu, "\uFFFD");

const working = ref(false);
const problem = ref("");
async function go() {
  if (shown.value.page) {
    emit("close");
    await router.push(shown.value.page);
    return;
  }
  if (!other || working.value || found.kind === "other") return;
  working.value = true;
  problem.value = "";
  const outcome = await other.open(found.url).catch(() => "noAnswer" as const);
  working.value = false;
  if (outcome === "opened") emit("close");
  else problem.value = $ts(`scan.${outcome}`, { host: found.host });
}

// To what was found and not to its button, which a key held down would press.
const heading = useTemplateRef<HTMLElement>("heading");
watch(heading, (shownNow) => shownNow?.focus(), { flush: "post" });
</script>

<template>
  <div class="space-y-4" data-scanned>
    <div v-if="!ready" class="grid h-24 place-items-center">
      <Spinner />
    </div>
    <template v-else>
      <div>
        <h3
          ref="heading"
          tabindex="-1"
          dir="auto"
          class="text-lg font-semibold text-balance wrap-anywhere outline-none"
        >
          {{ shown.title }}
        </h3>
        <p v-if="shown.detail" class="mt-1 text-sm text-pretty wrap-anywhere text-muted-foreground">
          {{ shown.detail }}
        </p>
      </div>
      <Textarea
        v-if="shown.text !== undefined"
        :model-value="plainly(shown.text)"
        readonly
        dir="ltr"
        rows="4"
        class="break-all"
        :label="$ts('scan.says')"
      />
      <p v-if="problem" role="alert" class="text-sm text-destructive">{{ problem }}</p>

      <template v-if="shown.button">
        <Button
          v-if="shown.page || other"
          class="h-auto min-h-11 w-full py-2 whitespace-normal wrap-anywhere"
          :aria-disabled="working || undefined"
          @click="go"
        >
          <Spinner v-if="working" size="sm" />
          {{ shown.button }}
        </Button>
        <a
          v-else-if="found.kind !== 'other'"
          :href="found.url"
          target="_blank"
          rel="noopener noreferrer"
          class="btn btn-primary h-auto min-h-11 w-full py-2 whitespace-normal wrap-anywhere"
          @click="emit('close')"
        >
          {{ shown.button }}
        </a>
      </template>
      <Button variant="outline" class="h-11 w-full" @click="emit('again')">
        {{ $ts("scan.again") }}
      </Button>
    </template>
  </div>
</template>
