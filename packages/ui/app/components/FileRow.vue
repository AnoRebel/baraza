<script setup lang="ts">
import type { SharedFile } from "@baraza/types";
import { EyeOff } from "lucide-vue-next";
import { dayOfMonth } from "#layers/ui/app/lib/dates";
import { iconFor, readableSize } from "#layers/ui/app/lib/files";
import { nameAt } from "#layers/ui/app/lib/names";

/**
 * A file as a line in a list: a recording, a document or any other, and a photo
 * or a video where the list has no tiles.
 */
const props = defineProps<{
  file: SharedFile;
  covered: boolean;
  /** The conversation it is in, which may have its own say in what downloads. */
  roomId?: string;
  /** What to call it, covered or not, where that is not decided here. */
  name?: string;
  /** Whether there is nothing to open, for this reader. */
  closed?: boolean;
}>();

defineSlots<{
  /** Under its name, in place of who sent it and when. */
  about?: () => unknown;
  /** At the end, in place of its size. */
  size?: () => unknown;
  /** Beside it, in place of the menu of what can be done with it. */
  actions?: () => unknown;
}>();

defineEmits<{ open: []; go: []; reply: []; download: []; remove: [] }>();

const { $t, $getLocale } = useI18n();
const { loaded, picture } = useFilePicture(props);
/** Not an animation, which would move, and is the whole file. */
const small = computed(() =>
  props.covered || props.closed || props.file.animated ? "" : picture.value,
);
</script>

<template>
  <div class="flex items-center rounded-lg transition-colors hover:bg-accent">
    <component
      :is="closed ? 'div' : 'button'"
      :type="closed ? undefined : 'button'"
      class="flex min-h-14 min-w-0 flex-1 items-center gap-2.5 rounded-lg py-1.5 pl-1.5 text-left focus-visible:ring-2 focus-visible:ring-ring focus-visible:outline-none"
      :title="covered || name ? undefined : file.filename"
      @click="closed || $emit('open')"
    >
      <img
        v-if="small"
        loading="lazy"
        :src="small"
        alt=""
        decoding="async"
        class="size-9 shrink-0 rounded-md bg-muted object-cover"
        @load="loaded = small"
      />
      <span v-else class="grid size-9 shrink-0 place-items-center rounded-md bg-primary/12">
        <component
          :is="covered ? EyeOff : iconFor(file)"
          class="size-4 text-primary"
          aria-hidden="true"
        />
      </span>
      <span class="min-w-0 flex-1">
        <span v-if="covered && !name" class="block truncate text-sm font-medium">
          {{ $t("attachment.markedSensitive") }}
        </span>
        <!-- Told its own direction, so that a name in Arabic keeps its ending
             in the right place, and still starts where the others do. -->
        <span v-else class="block truncate text-left text-sm font-medium" dir="auto">{{
          name ?? file.filename
        }}</span>
        <slot name="about">
          <span class="flex text-xs text-muted-foreground">
            <bdi class="truncate">{{ file.senderName || nameAt(file.sender) }}</bdi>
            <span class="shrink-0 whitespace-pre">
              · {{ dayOfMonth(file.createdAt, $getLocale()) }}</span
            >
          </span>
        </slot>
      </span>
      <span class="shrink-0 text-xs text-muted-foreground tabular">
        <slot name="size">
          {{ covered ? $t("attachment.clickToShow") : readableSize(file.size) }}
        </slot>
      </span>
    </component>

    <!-- Not the slot's own fallback, which an empty answer would bring back. -->
    <slot v-if="$slots.actions" name="actions" />
    <FileMenu
      v-else
      :file="file"
      :covered="covered"
      @go="$emit('go')"
      @reply="$emit('reply')"
      @download="$emit('download')"
      @remove="$emit('remove')"
    />
  </div>
</template>
