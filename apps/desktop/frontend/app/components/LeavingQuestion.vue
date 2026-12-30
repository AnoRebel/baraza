<script setup lang="ts">
import type { LeavingQuestion } from "~/composables/useDesktopNotifications";

/** Asks, or explains, before a notification leads to another baraza. */
const props = defineProps<{ question: LeavingQuestion }>();
const emit = defineEmits<{ confirm: []; cancel: [] }>();

const { $ts } = useI18n();
const say = (key: string, values?: Record<string, string>) =>
  $ts(`desktop.otherBaraza.${key}`, values);

const named = computed(() => ({
  server: props.question.target.server.replace(/^https?:\/\//, ""),
  who: props.question.target.who ?? "",
}));
const detail = computed(() => {
  const { why, target } = props.question;
  if (!why) return undefined;
  return say(
    why === "signedOut" && !target.who ? "signedOutDetailUnnamed" : `${why}Detail`,
    named.value,
  );
});
/** Lost only by going, and asking again goes nowhere yet. */
const outcome = computed(() =>
  props.question.why === "unreachable" ? [] : props.question.losing.map((what) => say(what)),
);
const confirmLabel = computed(() => {
  switch (props.question.why) {
    case "unknown":
      return say("seeList");
    case "unreachable":
      return $ts("action.retry");
    case "signedOut":
      return $ts("auth.signIn");
    default:
      return say("open");
  }
});
</script>

<template>
  <ConfirmDialog
    :title="say(question.why ? `${question.why}Title` : 'openTitle')"
    :detail="detail"
    :outcome="outcome"
    :harmless="!outcome.length"
    :confirm-label="confirmLabel"
    @cancel="emit('cancel')"
    @confirm="emit('confirm')"
  />
</template>
