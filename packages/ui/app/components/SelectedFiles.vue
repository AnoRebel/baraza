<script setup lang="ts">
import { Trash2 } from "lucide-vue-next";
import { Button } from "#layers/ui/app/components/ui/button";

/** How many files are picked out of a list, and the button that deletes them. */
defineProps<{ count: number }>();
defineEmits<{ remove: [] }>();
const { $t } = useI18n();
</script>

<template>
  <!-- Always there, so that a screen reader hears it change. -->
  <div class="sticky bottom-0 z-10">
    <div
      class="flex items-center justify-between gap-3"
      :class="count ? 'mb-2 rounded-lg border bg-surface-raised px-3 py-2 shadow-lg' : ''"
    >
      <p class="text-sm font-medium" role="status">
        <template v-if="count">
          {{
            count === 1 ? $t("files.mine.selectedOne") : $t("files.mine.selectedMany", { count })
          }}
        </template>
      </p>
      <Button v-if="count" variant="danger" class="h-11 px-4" @click="$emit('remove')">
        <Trash2 class="size-4" aria-hidden="true" />
        {{ $t("action.delete") }}
      </Button>
    </div>
  </div>
</template>
