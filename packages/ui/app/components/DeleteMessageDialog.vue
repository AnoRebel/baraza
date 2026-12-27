<script setup lang="ts">
import { Checkbox } from "#layers/ui/app/components/ui/checkbox";

/**
 * Asks before a message is deleted, and says what happens to its replies.
 *
 * They stay. Somebody who may delete anybody's message here can have them go
 * too, which is never what a hurried Enter does: the box starts empty.
 */
defineProps<{
  /** The message's text, so that it is recognised. */
  text: string;
  /** How many replies it has, as the button under it says. */
  replies: number;
  mayDeleteReplies: boolean;
}>();

const emit = defineEmits<{ cancel: []; confirm: [withReplies: boolean] }>();

const { $t, $ts } = useI18n();
const withReplies = ref(false);
</script>

<template>
  <ConfirmDialog
    :title="$ts('room.deleteThisMessage')"
    :detail="text"
    :confirm-label="$ts('action.delete')"
    @cancel="emit('cancel')"
    @confirm="emit('confirm', replies > 0 && mayDeleteReplies && withReplies)"
  >
    <div v-if="replies" class="mt-2 space-y-2 text-sm">
      <!-- Its line is kept while it is not said, so that nothing moves from
           under a finger. -->
      <p class="min-h-5">
        <template v-if="!(mayDeleteReplies && withReplies)">
          {{ replies === 1 ? $t("room.replyStays") : $t("room.repliesStay", { count: replies }) }}
        </template>
      </p>
      <label
        v-if="mayDeleteReplies"
        class="flex w-fit cursor-pointer items-center gap-2 pointer-coarse:min-h-11"
      >
        <Checkbox v-model="withReplies" />
        {{ $t("room.deleteRepliesToo") }}
      </label>
    </div>
  </ConfirmDialog>
</template>
