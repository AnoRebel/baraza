<script setup lang="ts">
import type { MessageVia } from "@baraza/types";
import { Avatar } from "#layers/ui/app/components/ui/avatar";
import TimelineMessage from "#layers/ui/app/components/TimelineMessage.vue";
import { MessageGroup } from "#layers/ui/app/components/ui/message";
import { crashOf, crashedIn, focusLost } from "#layers/ui/app/lib/crash";
import { atTime } from "#layers/ui/app/lib/dates";
import { nameAt } from "#layers/ui/app/lib/names";
import type { MessageRun, ShownMessage } from "#layers/ui/app/lib/timeline";
import type { useReactions } from "#layers/ui/app/composables/useReactions";

/*
 * A run of messages from one sender: their name and avatar once, then each
 * message. Shared by a channel and a thread, so a reply from a program is
 * labelled as one in a thread exactly as it is in the channel.
 */
const props = defineProps<{
  run: MessageRun;
  inThread?: boolean;
  /** What its messages are reacted to with; not needed where the slot draws them. */
  reactions?: ReturnType<typeof useReactions>;
  idPrefix?: string;
}>();

const { $t, $ts } = useI18n();

/*
 * The messages that could not be drawn, which leave a line where they stood.
 * Caught here for all of them, whatever in one failed, so that a message costs
 * nothing more to draw. The line is read in its place and never announced: a
 * hundred of them would be.
 *
 * Kept with what each one was, so that it is tried again once it is something
 * else. Not by the message itself: every event makes them all anew.
 */
const failed = shallowRef<ReadonlyMap<string, string>>(new Map());
const asItIs = (message: ShownMessage) => {
  const { id, body, removed, controlsVersion, attachments, removedFiles } = message;
  const reactions = props.reactions?.forEvent(id);
  return JSON.stringify([body, removed, controlsVersion, attachments, removedFiles, reactions]);
};
const hasFailed = (message: ShownMessage) =>
  failed.value.has(message.id) && failed.value.get(message.id) === asItIs(message);

/** Who sent it, or when, could not be shown; the address they have can be. */
const plainHeading = ref(false);
onErrorCaptured((error, instance, info) => {
  if (crashOf(info) !== "part") return;
  const at = crashedIn(instance, ({ type }) => type === TimelineMessage);
  if (!at) {
    // What is left is the heading, unless that is plain already.
    if (plainHeading.value) return;
    console.error(error);
    plainHeading.value = true;
    return false;
  }
  console.error(error);
  const message = at.props.message as ShownMessage;
  const { id } = message;
  const held = !focusLost();
  failed.value = new Map([...failed.value, [id, asItIs(message)]]);
  void nextTick(() => {
    if (held && focusLost()) document.getElementById(rowId(id))?.focus({ preventScroll: true });
  });
  return false;
});

const rowId = (id: string) => `${props.idPrefix ?? ""}message-${id}`;

/** Chosen with :is below, since a v-if there would wrap every message once more. */
const FailedLine = ({ message }: { message: { id: string } }) =>
  h(
    "p",
    {
      id: rowId(message.id),
      "data-message-id": message.id,
      "data-on-ground": "",
      tabindex: -1,
      class: "px-1 py-1.5 text-sm text-muted-foreground italic outline-none",
    },
    $ts("crash.message"),
  );

/**
 * The program a run came from, when it was not a person — read from the
 * message's own content, where the server put it and nothing a sender supplies
 * can add or remove it.
 */
function viaOf(run: MessageRun): MessageVia | undefined {
  return (run.items[0]?.content as { via?: MessageVia } | undefined)?.via;
}

/** What to call whoever sent a run: a program by its name, a person by theirs. */
function senderOf(run: MessageRun): string {
  return viaOf(run)?.name || run.items[0]?.senderName || nameAt(run.sender);
}
</script>

<template>
  <MessageGroup :mine="run.mine">
    <p v-if="plainHeading" class="px-0.5 text-xs font-semibold" data-on-ground>{{ run.sender }}</p>
    <div
      v-else
      class="flex items-center gap-2 px-0.5"
      :class="run.mine ? 'flex-row-reverse' : 'flex-row'"
      data-on-ground
    >
      <Avatar :address="viaOf(run) ? undefined : run.sender" :name="senderOf(run)" size="sm" />
      <span class="text-xs font-semibold">
        {{ run.mine ? $t("room.you") : senderOf(run) }}
      </span>
      <!-- A program is named as one, in words, so nobody reads a webhook's or
           a bot's message as a person's. -->
      <span
        v-if="viaOf(run)"
        class="rounded border border-border px-1 text-[0.625rem] font-medium tracking-wide text-muted-foreground uppercase"
        data-sender-kind
      >
        {{
          viaOf(run)!.kind === "automatic"
            ? $t("autoReply.badge")
            : viaOf(run)!.kind === "bot"
              ? $t("integrations.bot")
              : $t("integrations.webhook")
        }}
      </span>
      <time class="text-[0.6875rem] text-muted-foreground" :datetime="run.at">
        {{ atTime(run.at) }}
      </time>
    </div>

    <!-- Replaced by the sample chat in settings, which has nothing to act on. -->
    <slot>
      <component
        :is="hasFailed(message) ? FailedLine : TimelineMessage"
        v-for="(message, position) in run.items"
        :key="message.id"
        :message="message"
        :mine="run.mine"
        :sender="run.sender"
        :position="position"
        :in-thread="inThread"
        :reactions="reactions!"
        :id-prefix="idPrefix"
      />
    </slot>
  </MessageGroup>
</template>
