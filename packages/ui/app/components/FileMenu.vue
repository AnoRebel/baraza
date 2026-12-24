<script setup lang="ts">
import type { SharedFile } from "@baraza/types";
import { CornerUpLeft, Download, MessageSquareText, MoreVertical } from "lucide-vue-next";
import type { MenuItem } from "#layers/ui/app/components/ContextMenu.vue";
import { Button } from "#layers/ui/app/components/ui/button";

/**
 * What can be done with a shared file, wherever it is shown: its tile, its
 * row, or the viewer.
 */
defineOptions({ inheritAttrs: false });

const props = defineProps<{
  file: SharedFile;
  /** Neither named nor offered to save, until somebody chooses to see it. */
  covered?: boolean;
}>();

const emit = defineEmits<{ go: []; reply: []; download: [] }>();

const { $ts } = useI18n();
const { open, position, items, showFrom, close } = useContextMenu();

const name = computed(() =>
  props.covered
    ? $ts("files.optionsForSensitive")
    : $ts("conversation.optionsFor", { name: props.file.filename }),
);

function show(event: MouseEvent) {
  const menu: MenuItem[] = [
    { label: $ts("files.goToMessage"), icon: CornerUpLeft, action: () => emit("go") },
    { label: $ts("action.reply"), icon: MessageSquareText, action: () => emit("reply") },
  ];
  if (!props.covered) {
    menu.push({
      label: $ts("attachment.download"),
      icon: Download,
      action: () => emit("download"),
    });
  }
  showFrom(event.currentTarget as Element, menu);
}
</script>

<template>
  <Button
    variant="ghost"
    size="icon"
    v-bind="$attrs"
    class="size-11 shrink-0"
    aria-haspopup="menu"
    :aria-expanded="open"
    :label="name"
    @click="show"
  >
    <slot><MoreVertical class="size-4" aria-hidden="true" /></slot>
  </Button>
  <ContextMenu
    v-if="open"
    :items="items"
    :x="position.x"
    :y="position.y"
    :label="name"
    @close="close"
  />
</template>
