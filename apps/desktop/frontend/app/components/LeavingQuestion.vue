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
/** Lost only by going, which the other two do not. */
const outcome = computed(() =>
  props.question.why === "unknown" || props.question.why === "unreachable"
    ? []
    : props.question.losing.map((what) => say(what)),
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
    :detail="question.why && say(`${question.why}Detail`, named)"
    :outcome="outcome"
    :confirm-label="confirmLabel"
    @cancel="emit('cancel')"
    @confirm="emit('confirm')"
  />
</template>
