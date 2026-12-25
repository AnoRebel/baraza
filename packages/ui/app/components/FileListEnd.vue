<script setup lang="ts">
import { useIntersectionObserver } from "@vueuse/core";
import { Button } from "#layers/ui/app/components/ui/button";
import { MoreDetails } from "#layers/ui/app/components/ui/details";
import { Skeleton } from "#layers/ui/app/components/ui/skeleton";
import { Spinner } from "#layers/ui/app/components/ui/spinner";

/**
 * What follows the last line read of a list: that more is coming, that it could
 * not be read, or that there is nothing. Reads on by itself while in sight.
 */
const props = defineProps<{
  loading: boolean;
  /** What went wrong, in the server's or the network's words. */
  failure: string | null;
  /** Whether the list has anything above this. */
  started: boolean;
  /** What to say of a list with nothing in it. */
  empty?: string;
}>();
const emit = defineEmits<{ more: []; retry: [] }>();
const { $t } = useI18n();

const end = ref<HTMLElement | null>(null);
const inSight = ref(false);
useIntersectionObserver(end, (entries) => (inSight.value = entries.at(-1)!.isIntersecting));
watch([inSight, () => props.loading], () => {
  if (inSight.value && !props.loading && !props.failure) emit("more");
});
</script>

<template>
  <div>
    <div v-if="loading && !started" class="space-y-2">
      <Skeleton v-for="n in 5" :key="n" class="h-12 rounded-lg" />
    </div>
    <div v-else-if="loading" class="grid place-items-center py-3"><Spinner /></div>

    <div v-else-if="failure" class="space-y-2 py-4 text-sm">
      <p role="alert">{{ $t("files.couldNotLoad") }}</p>
      <Button variant="outline" class="h-11 px-4" @click="$emit('retry')">
        {{ $t("action.retry") }}
      </Button>
      <MoreDetails>{{ failure }}</MoreDetails>
    </div>

    <p v-else-if="empty" class="py-10 text-center text-sm" role="status">{{ empty }}</p>
    <div ref="end" class="h-px" />
  </div>
</template>
