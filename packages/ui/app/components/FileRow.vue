<script setup lang="ts">
import type { SharedFile } from "@baraza/types";
import { EyeOff } from "lucide-vue-next";
import { dayOfMonth } from "#layers/ui/app/lib/dates";
import { iconFor, readableSize } from "#layers/ui/app/lib/files";
import { nameAt } from "#layers/ui/app/lib/names";

/** A recording, a document or any other file, as a line in a list. */
defineProps<{ file: SharedFile; covered: boolean }>();

defineEmits<{ open: []; go: []; reply: []; download: []; remove: [] }>();

const { $t, $getLocale } = useI18n();
</script>

<template>
  <div class="flex items-center rounded-lg transition-colors hover:bg-accent">
    <button
      type="button"
      class="flex min-h-14 min-w-0 flex-1 items-center gap-2.5 rounded-lg py-1.5 pl-1.5 text-left focus-visible:ring-2 focus-visible:ring-ring focus-visible:outline-none"
      :title="covered ? undefined : file.filename"
      @click="$emit('open')"
    >
      <span class="grid size-9 shrink-0 place-items-center rounded-md bg-primary/12">
        <component
          :is="covered ? EyeOff : iconFor(file)"
          class="size-4 text-primary"
          aria-hidden="true"
        />
      </span>
      <span class="min-w-0 flex-1">
        <span v-if="covered" class="block truncate text-sm font-medium">
          {{ $t("attachment.markedSensitive") }}
        </span>
        <!-- Told its own direction, so that a name in Arabic keeps its ending
             in the right place, and still starts where the others do. -->
        <span v-else class="block truncate text-left text-sm font-medium" dir="auto">{{
          file.filename
        }}</span>
        <span class="flex text-xs text-muted-foreground">
          <bdi class="truncate">{{ file.senderName || nameAt(file.sender) }}</bdi>
          <span class="shrink-0 whitespace-pre">
            · {{ dayOfMonth(file.createdAt, $getLocale()) }}</span
          >
        </span>
      </span>
      <span class="shrink-0 text-xs text-muted-foreground tabular">
        {{ covered ? $t("attachment.clickToShow") : readableSize(file.size) }}
      </span>
    </button>

    <FileMenu
      :file="file"
      :covered="covered"
      @go="$emit('go')"
      @reply="$emit('reply')"
      @download="$emit('download')"
      @remove="$emit('remove')"
    />
  </div>
</template>
