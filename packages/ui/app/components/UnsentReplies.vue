<script lang="ts">
/*
 * Those already put in a message box. They are only let go of once they are
 * stored there, which a full device refuses, and must not be added again.
 */
const placed = new Set<string>();
</script>

<script setup lang="ts">
import { useClipboard } from "@vueuse/core";
import { Button } from "#layers/ui/app/components/ui/button";
import type { UnsentReply } from "#layers/ui/app/composables/useUnsentReplies";

/**
 * Gives back what somebody typed in a notification and could not send: into the
 * message box, or, where there is none to write in, to be read here.
 */
const props = defineProps<{
  roomId: string;
  /** The thread, when it is the thread's message box. */
  threadRoot?: string;
  /** Where that box keeps what is being written. */
  draftKey: string;
  /** Whether they can write there. */
  usable: boolean;
}>();

const { $t } = useI18n();
const { user } = useAuth();
const drafts = useDrafts();
const kept = useUnsentReplies()!;
const { copy, copied, text: lastCopied } = useClipboard({ legacy: true });

const shown = ref<UnsentReply[]>([]);

watch(
  [
    () => props.draftKey,
    () => props.usable,
    () => user.value?.address,
    kept.changed,
    () => props.threadRoot,
  ],
  async ([key, usable, who], _, onCleanup) => {
    let current = true;
    // Not at once: pressing a notification brings back a window that may be on
    // its way from one conversation to another.
    const { roomId, threadRoot } = props;
    const moment = setTimeout(() => kept.opened?.(roomId, threadRoot), 1000);
    onCleanup(() => {
      current = false;
      clearTimeout(moment);
    });
    const place = async () => {
      const found = who ? await kept.of(who, props.roomId, props.threadRoot).catch(() => []) : [];
      if (!current) return;

      shown.value = usable ? [] : found;
      if (!usable) return;
      const safe = found.filter(({ token, text }) => {
        if (placed.has(token)) return false;
        placed.add(token);
        return drafts.add(key, text, token);
      });
      if (safe.length) await kept.letGo(safe.map(({ token }) => token)).catch(() => {});
    };
    await (kept.alone ? kept.alone(place) : place()).catch(() => {});
  },
  { immediate: true },
);

async function remove(reply: UnsentReply) {
  await kept.letGo([reply.token]);
  shown.value = shown.value.filter((other) => other !== reply);
}
</script>

<template>
  <div
    v-if="shown.length"
    class="mb-1.5 max-h-60 space-y-2 overflow-y-auto rounded-xl border bg-surface px-3 py-2.5 text-sm"
    data-unsent-replies
  >
    <div v-for="reply in shown" :key="reply.token">
      <p class="font-medium">
        {{
          reply.state === "unsure"
            ? $t("notification.actions.replyMaybeNotSent")
            : $t("notification.actions.replyNotSent")
        }}
      </p>
      <p class="break-words whitespace-pre-wrap">{{ reply.text }}</p>
      <div class="mt-1 flex gap-1.5">
        <Button variant="outline" size="small" @click="copy(reply.text)">
          {{ copied && lastCopied === reply.text ? $t("action.copied") : $t("action.copy") }}
        </Button>
        <Button variant="ghost" size="small" @click="remove(reply)">{{
          $t("action.delete")
        }}</Button>
      </div>
    </div>
    <p class="text-muted-foreground">{{ $t("notification.actions.cannotWriteHere") }}</p>
  </div>
</template>
