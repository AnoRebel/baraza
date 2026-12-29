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
const { found } = props;

const hostOf = (address: string) =>
  URL.parse(address.includes("://") ? address : `https://${address}`)?.host;
const at = found.kind === "other" ? undefined : found.host;
/** The baraza in use, by the address it is reached at. */
let using = other ? undefined : window.location.host;
/** Whether that is where the code leads, or where the one in use says it is. */
let here = false;
const claimed = at !== undefined && at === hostOf(info.value?.canonicalAddress ?? "");

let person: PersonHit | null = null;
let room: Room | null = null;
/** Whether this baraza is connected to the one it is on. */
let connected = false;
/** Whether it is on the list the desktop application keeps. */
let known = false;

async function lookUp() {
  if (found.kind === "other") return;
  const failed = () => null;
  const { url } = found;
  if (other) using = hostOf(await other.using());
  here = at === using;
  if (!here) known = (await other?.known(url)) ?? false;
  // On the desktop that is only what it says of itself: one on the list goes
  // before it, and an invitation goes to nobody but the address in it.
  here ||= claimed && !(other && (known || found.kind === "invitation"));
  if (!user.value) return;

  if (!here && (found.kind === "channel" || found.kind === "baraza")) {
    const servers = await api
      .get<ConnectedServer[] | null>("/api/federation/servers")
      .catch(failed);
    connected = Boolean(servers?.some(({ domain }) => hostOf(domain) === at));
  }
  if (here && found.kind === "person")
    person = await api
      .get<PersonHit>(`/api/people/${encodeURIComponent(found.username)}`)
      .catch(failed);
  // One on a connected baraza is here too, once somebody here is in it.
  if (found.kind === "channel" && (here || connected))
    room = await rooms.get(found.roomId).catch(failed);
}
/** Said once, so that no late answer changes the button under a finger. */
const shown = shallowRef<Shown | null>(null);
// A name is worth a moment. Without it the button still leads to the same page.
void Promise.race([lookUp(), new Promise((resolve) => setTimeout(resolve, 4000))])
  .catch(() => {})
  .finally(() => {
    const said = describe();
    // It goes by an address of its own, so the button says which.
    const named = other && here && at !== using && said.button;
    shown.value = named ? { ...said, button: $ts("scan.openNamed", { name: using! }) } : said;
  });

interface Shown {
  title: string;
  detail?: string;
  /** Shown as it is written, and never as a link. */
  text?: string;
  button?: string;
  /** A page of this baraza. Without one, the button leads to the other. */
  page?: string;
}

function describe(): Shown {
  if (found.kind === "other") return { title: $ts("scan.notOurs"), text: found.text };
  const { kind, host, url } = found;
  const outward =
    other && !known ? $ts("scan.add", { host }) : $ts("scan.openNamed", { name: host });
  const page = here ? new URL(url).pathname : undefined;
  // Nobody has looked whether it is one, except of those on a list.
  const elsewhere = $ts(
    known || connected ? "scan.elsewhere" : other ? "scan.addHint" : "scan.elsewhereUnchecked",
  );

  if (kind === "person") {
    const name = person ? nameOf(person) : found.username;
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
    if (room) {
      const { name, member, visibility } = room;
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
    return connected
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
          title: $ts("scan.anInvitation", { host }),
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
  if (known || connected) return { title: host, detail: elsewhere, button: outward };
  // Only the desktop application can ask whether it is one, and it does on adding it.
  return other
    ? { title: host, detail: $ts("scan.addHint"), button: outward }
    : { title: $ts("scan.address"), detail: $ts("scan.addressHint"), text: url };
}

/** With what would turn the text round, or put part of it out of sight, made plain to see. */
const plainly = (text: string) =>
  text.replace(/[\p{Cf}\p{Default_Ignorable_Code_Point}\u2800]|\s{8,}/gu, "\uFFFD");

// Closing the scanner, or scanning again, is no longer waiting for an answer.
const waiting = new AbortController();
onBeforeUnmount(() => waiting.abort());
const working = ref(false);
const problem = ref("");
/** What else can be done: add one that did not say what it is, or the one it leads to. */
const offer = shallowRef<{ label: string; url: string; anyway: boolean } | null>(null);
async function go() {
  const page = shown.value?.page;
  if (page) {
    emit("close");
    await router.push(page);
    return;
  }
  if (found.kind !== "other") await add(found.url);
}

async function add(url: string, anyway = false) {
  if (!other || working.value) return;
  working.value = true;
  problem.value = "";
  offer.value = null;
  const host = hostOf(url)!;
  const outcome = await other.open(url, waiting.signal, anyway).catch(() => "noAnswer" as const);
  working.value = false;
  if (outcome === "opened") emit("close");
  else if (typeof outcome === "object") {
    // The same page, at the address it leads to.
    const there = new URL(new URL(url).pathname, outcome.leadsTo);
    problem.value = $ts("scan.leadsTo", { host, other: there.host });
    if (outcome.unsure) problem.value += ` ${$ts("scan.unsure", { host: there.host })}`;
    offer.value = {
      label: outcome.unsure ? $ts("scan.addAnyway") : $ts("scan.add", { host: there.host }),
      url: there.href,
      anyway: outcome.unsure,
    };
  } else if (outcome !== "stopped") {
    problem.value = $ts(`scan.${outcome}`, { host });
    if (outcome === "unsure") offer.value = { label: $ts("scan.addAnyway"), url, anyway: true };
  }
}

const detailId = useId();
// To what was found and not to its button, which a key held down would press.
const heading = useTemplateRef<HTMLElement>("heading");
watch(heading, (shownNow) => shownNow?.focus(), { flush: "post" });
</script>

<template>
  <div class="space-y-4" data-scanned>
    <div v-if="!shown" class="grid h-24 place-items-center">
      <Spinner />
    </div>
    <template v-else>
      <div>
        <h3
          ref="heading"
          tabindex="-1"
          :aria-describedby="shown.detail ? detailId : undefined"
          dir="auto"
          class="text-lg font-semibold text-balance wrap-anywhere outline-none"
        >
          {{ shown.title }}
        </h3>
        <p
          v-if="shown.detail"
          :id="detailId"
          class="mt-1 text-sm text-pretty wrap-anywhere text-muted-foreground"
        >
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
      <p v-if="problem" role="alert" class="text-sm wrap-anywhere text-destructive">
        {{ problem }}
      </p>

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
      <Button
        v-if="offer"
        variant="outline"
        class="h-auto min-h-11 w-full py-2 whitespace-normal wrap-anywhere"
        @click="add(offer.url, offer.anyway)"
      >
        {{ offer.label }}
      </Button>
    </template>
  </div>
</template>
