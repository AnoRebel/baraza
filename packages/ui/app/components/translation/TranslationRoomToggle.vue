<script setup lang="ts">
import { Languages } from "lucide-vue-next";

import { Button } from "#layers/ui/app/components/ui/button";

/**
 * Translating one conversation automatically, from its header.
 *
 * A toggle rather than a menu: it is on or off for this conversation, and
 * aria-pressed says which to somebody who cannot see the highlight. Where no
 * provider is usable yet the press goes to settings instead, since a toggle
 * that turned on and translated nothing would look broken.
 */

const props = defineProps<{ roomId: string }>();

const { $ts } = useI18n();
const { offered, available, on, busy, toggle } = useRoomTranslation(() => props.roomId);
</script>

<template>
  <Button
    v-if="offered"
    variant="ghost"
    size="icon"
    :class="on ? 'bg-accent text-accent-foreground' : ''"
    :label="
      !available
        ? $ts('translation.setUp')
        : on
          ? $ts('translation.stopTranslatingConversation')
          : $ts('translation.translateConversation')
    "
    :aria-pressed="available ? on : undefined"
    :disabled="busy"
    @click="toggle"
  >
    <Languages class="size-3.5" />
  </Button>
</template>
