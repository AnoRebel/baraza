<script setup lang="ts">
import { isApiError, type ChatLook } from "@baraza/types";
import { useElementSize } from "@vueuse/core";
import { ImageUp, RotateCcw, Trash2 } from "lucide-vue-next";

import { Bubble } from "#layers/ui/app/components/ui/bubble";
import { Button } from "#layers/ui/app/components/ui/button";
import { Message as MessageRow } from "#layers/ui/app/components/ui/message";
import { Separator } from "#layers/ui/app/components/ui/separator";
import { CHAT_COLOURS, CHAT_PATTERNS, drawLook, UNCHOSEN } from "#layers/ui/app/lib/chat-look";
import {
  chatPicture,
  LARGEST_PICTURE,
  PICTURE_TYPES,
  PictureRefused,
} from "#layers/ui/app/lib/chat-picture";
import type { MessageRun } from "#layers/ui/app/lib/timeline";

/**
 * How somebody's own chats look: a colour for each side's messages, what is
 * behind them, and a small chat that shows it as they choose.
 *
 * Beside AppearanceChooser wherever that is: the settings page, the desktop
 * client's appearance window and the appearance dialog.
 */

const { $t, $ts } = useI18n();
const { user } = useAuth();
const { highContrast } = useInterfacePreferences();
const { look, picture, refresh, set, setPicture, removePicture, reset } = useChatLook();

// Changed on another device, perhaps, each time these are opened.
const section = useTemplateRef<HTMLElement>("section");
const { height } = useElementSize(section);
watch(
  () => height.value > 0,
  (shown) => shown && refresh(),
);

const id = useId();

/*
 * What is being tried while a slider moves or the colour picker is open. Shown
 * at once in the sample, and kept only when they let go: each choice kept is
 * sent to the account.
 */
const trying = ref<Partial<ChatLook>>({});
const sample = computed(() => drawLook({ ...look.value, ...trying.value }, picture.value));

function choose(change: Parameters<typeof set>[0]) {
  trying.value = {};
  problem.value = "";
  set(change);
}

const sides = [
  { side: "mine", usual: "bg-primary text-primary-foreground" },
  { side: "others", usual: "bg-surface-raised text-foreground" },
] as const;

/** The sample's two messages, this morning, as a conversation groups them. */
function run(mine: boolean, minute: number): MessageRun {
  return {
    sender: mine ? (user.value?.address ?? "") : $ts("chatLook.sample.name"),
    mine,
    at: new Date(new Date().setHours(9, minute, 0, 0)).toISOString(),
    items: [],
  };
}
const runs = [
  { run: run(false, 12), words: "chatLook.sample.theirs" },
  { run: run(true, 14), words: "chatLook.sample.yours" },
];

/* ------------------------------------------------------------ background */

const grounds = [
  { value: "", label: "chatLook.plain" },
  { value: "colour", label: "chatLook.colour" },
  { value: "pattern", label: "chatLook.pattern" },
  { value: "picture", label: "chatLook.picture" },
] as const;

const file = useTemplateRef<HTMLInputElement>("file");

/* A colour or a pattern never picked starts as the first of them, so that the
   press is seen to do something. */
function chooseGround(background: (typeof grounds)[number]["value"]) {
  if (background === "picture" && !look.value.picture) return file.value?.click();
  choose({
    background,
    ...(background === "colour" && !look.value.colour && { colour: CHAT_COLOURS[0].soft }),
    ...(background === "pattern" && !look.value.pattern && { pattern: CHAT_PATTERNS[0] }),
  });
}

/** How many pictures are on their way. Each waits for the one before it. */
const sending = ref(0);
const problem = ref("");

async function chosen(event: Event) {
  const input = event.target as HTMLInputElement;
  const picked = input.files?.[0];
  // Cleared, so choosing the same file again still counts as a choice.
  input.value = "";
  problem.value = "";
  if (!picked) return;
  sending.value++;
  try {
    await setPicture(chatPicture(picked));
  } catch (cause) {
    problem.value = whyNot(cause, picked);
  } finally {
    sending.value--;
  }
}

/** What the server answered, or nothing where it was never reached. */
const statusOf = (cause: unknown) => (isApiError(cause) ? cause.status : 0);

/** Why there is no new picture, and what to do about it. */
function whyNot(cause: unknown, picked: File): string {
  if (cause instanceof PictureRefused && cause.why === "kind") return $ts("chatLook.notAPicture");
  if (cause instanceof PictureRefused && cause.why === "size") {
    return $ts("avatar.tooLarge", {
      size: Math.ceil(picked.size / 1024 / 1024),
      limit: LARGEST_PICTURE,
    });
  }
  if (cause instanceof PictureRefused) return $ts("avatar.unreadable");
  switch (statusOf(cause)) {
    case 0:
      return $ts("chatLook.notSent");
    case 413:
      return $ts("chatLook.tooLarge");
    case 415:
      return $ts("avatar.unreadable");
    case 503:
      return $ts("chatLook.noPictures");
    case 507:
      return $ts("chatLook.noRoom");
    default:
      return $ts("chatLook.notSentYet");
  }
}

const background = useTemplateRef<HTMLElement>("background");
async function remove(how: () => Promise<void>) {
  trying.value = {};
  problem.value = "";
  try {
    await how();
  } catch (cause) {
    problem.value = $ts(statusOf(cause) ? "chatLook.notRemovedYet" : "chatLook.notRemoved");
  }
  // The button that was pressed goes with the picture.
  await nextTick();
  if (document.activeElement === document.body) {
    background.value?.querySelector<HTMLElement>("[aria-pressed='true']")?.focus({
      preventScroll: true,
    });
  }
}
</script>

<template>
  <section ref="section" :aria-labelledby="`${id}-title`" class="scroll-mt-4 space-y-4">
    <div>
      <h3 :id="`${id}-title`" class="text-xs font-semibold">{{ $t("chatLook.title") }}</h3>
      <p class="mt-1 text-xs text-muted-foreground">{{ $t("chatLook.onlyYou") }}</p>
      <p v-if="highContrast" class="mt-2 text-xs font-medium" data-look-unused>
        {{ $t("chatLook.highContrast") }}
      </p>
    </div>

    <!-- In sight while the choices below it are made, where there is the height
         for both. A picture of a chat, so nothing in it can be reached. -->
    <div class="sample z-10 overflow-hidden rounded-xl border shadow-sm">
      <div
        v-bind="sample"
        role="img"
        :aria-label="$ts('chatLook.sample.label')"
        class="space-y-3 bg-background px-3 pt-1 pb-3"
        data-chat-sample
      >
        <Separator :label="$ts('room.today')" />
        <TimelineGroup v-for="each in runs" :key="each.words" :run="each.run">
          <MessageRow :mine="each.run.mine">
            <Bubble
              :variant="each.run.mine ? 'mine' : 'default'"
              :align="each.run.mine ? 'end' : 'start'"
            >
              <MessageBody :body="$ts(each.words)" />
            </Bubble>
          </MessageRow>
        </TimelineGroup>
      </div>
    </div>

    <div class="choices space-y-4">
      <div v-for="{ side, usual } in sides" :key="side">
        <h4 :id="`${id}-${side}`" class="text-xs font-semibold">{{ $t(`chatLook.${side}`) }}</h4>
        <ChatLookColours
          class="mt-1 -ml-2"
          :labelledby="`${id}-${side}`"
          :usual="usual"
          :model-value="look[side]"
          @update:model-value="choose({ [side]: $event })"
          @trying="trying = $event ? { [side]: $event } : {}"
        />
      </div>

      <div ref="background">
        <h4 :id="`${id}-background`" class="text-xs font-semibold">
          {{ $t("chatLook.background") }}
        </h4>
        <div class="mt-2 flex flex-wrap gap-1.5" role="group" :aria-labelledby="`${id}-background`">
          <Button
            v-for="{ value, label } in grounds"
            :key="value"
            :variant="look.background === value ? 'primary' : 'outline'"
            :aria-pressed="look.background === value"
            @click="chooseGround(value)"
          >
            <span :id="`${id}-ground-${value}`">{{ $t(label) }}</span>
          </Button>
        </div>

        <ChatLookColours
          v-if="look.background === 'colour'"
          class="mt-1 -ml-2"
          soft
          :labelledby="`${id}-ground-colour`"
          :model-value="look.colour"
          @update:model-value="choose({ colour: $event })"
          @trying="trying = $event ? { colour: $event } : {}"
        />

        <div
          v-if="look.background === 'pattern'"
          class="patterns mt-2 grid gap-2"
          role="group"
          :aria-labelledby="`${id}-ground-pattern`"
        >
          <button
            v-for="pattern in CHAT_PATTERNS"
            :key="pattern"
            type="button"
            class="cursor-pointer rounded-lg border p-1.5 text-left transition-colors hover:bg-accent focus-visible:ring-2 focus-visible:ring-ring focus-visible:outline-none"
            :aria-pressed="look.pattern === pattern"
            @click="choose({ pattern })"
          >
            <span
              v-bind="drawLook({ ...UNCHOSEN, background: 'pattern', pattern })"
              class="block h-14 rounded-md border bg-background"
            />
            <span class="block px-1 pt-1.5 text-xs font-medium">
              {{ $t(`chatLook.patterns.${pattern}`) }}
            </span>
          </button>
        </div>

        <div v-if="look.background === 'picture'" class="mt-3">
          <label :for="`${id}-strength`" class="text-xs">{{ $t("chatLook.strength") }}</label>
          <div class="mt-1 flex items-center gap-3">
            <input
              :id="`${id}-strength`"
              type="range"
              min="10"
              max="100"
              step="5"
              class="h-11 min-w-0 flex-1 cursor-pointer accent-primary"
              :value="trying.strength ?? look.strength"
              :aria-valuetext="`${trying.strength ?? look.strength}%`"
              @input="trying = { strength: Number(($event.target as HTMLInputElement).value) }"
              @change="choose({ strength: Number(($event.target as HTMLInputElement).value) })"
            />
            <span class="tabular w-12 shrink-0 text-right text-xs" aria-hidden="true">
              {{ trying.strength ?? look.strength }}%
            </span>
          </div>
        </div>

        <!-- Wherever there is a picture, in use or not: it takes up space until
             it is removed. -->
        <div v-if="look.picture" class="mt-2 flex flex-wrap gap-1.5">
          <Button v-if="look.background === 'picture'" variant="outline" @click="file?.click()">
            <ImageUp class="size-3.5" aria-hidden="true" />
            {{ $t("chatLook.choose") }}
          </Button>
          <Button variant="ghost" @click="remove(removePicture)">
            <Trash2 class="size-3.5" aria-hidden="true" />
            {{ $t("chatLook.remove") }}
          </Button>
        </div>
        <input
          ref="file"
          type="file"
          hidden
          :accept="PICTURE_TYPES.join(',')"
          :aria-label="$ts('chatLook.choose')"
          @change="chosen"
        />

        <p role="status" class="text-xs text-muted-foreground" :class="sending ? 'mt-2' : ''">
          {{ sending ? $t("chatLook.sending") : "" }}
        </p>
        <p v-if="problem" role="alert" class="mt-2 text-xs text-destructive">{{ problem }}</p>
      </div>

      <Button variant="outline" @click="remove(reset)">
        <RotateCcw class="size-3.5" aria-hidden="true" />
        {{ $t("chatLook.reset") }}
      </Button>
    </div>
  </section>
</template>

<!-- Here rather than as utilities, which would be in everybody's first load. -->
<style scoped>
@media (min-height: 40rem) {
  .sample {
    position: sticky;
    top: 0;
  }

  /* What the keyboard reaches is not to stop behind the sample. */
  .choices :deep(:is(button, input)) {
    scroll-margin-top: 16rem;
  }
}

.patterns {
  grid-template-columns: repeat(auto-fit, minmax(7rem, 1fr));
}

.patterns button[aria-pressed="true"] {
  border-color: var(--primary);
  background: color-mix(in oklab, var(--primary) 5%, transparent);
}
</style>
