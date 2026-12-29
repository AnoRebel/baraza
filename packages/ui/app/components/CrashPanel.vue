<script setup lang="ts">
import { TriangleAlert } from "lucide-vue-next";
import { Button } from "#layers/ui/app/components/ui/button";
import { MoreDetails } from "#layers/ui/app/components/ui/details";
import { Spinner } from "#layers/ui/app/components/ui/spinner";
import { crashDetails } from "#layers/ui/app/lib/crash";

/**
 * What stands where a part of the application could not be shown. Drawn by
 * CrashGuard, which says when.
 */
defineProps<{
  error: unknown;
  /** Its file could not be fetched, rather than it failing. */
  missing: boolean;
  /** Fetching it failed again, so only opening the page anew is left. */
  again: boolean;
  /** Whether it can be put away, as the panel it stands for can. */
  closable: boolean;
  /** Whether trying again is still waiting for something. */
  trying: boolean;
}>();
const emit = defineEmits<{ retry: []; close: [] }>();

const { $t } = useI18n();
const { version } = useRuntimeConfig().public;
const heading = useId();
const reload = () => reloadNuxtApp({ force: true });
</script>

<template>
  <section
    data-crash
    :aria-labelledby="heading"
    tabindex="-1"
    class="flex min-h-0 flex-1 flex-col overflow-y-auto p-4 outline-none"
  >
    <div class="m-auto w-full max-w-sm">
      <TriangleAlert class="size-5 text-muted-foreground" aria-hidden="true" />
      <div role="alert">
        <h2 :id="heading" class="mt-2 text-sm font-semibold">{{ $t("crash.title") }}</h2>
        <p class="mt-1 text-sm text-muted-foreground">
          {{ missing ? $t("crash.notFetched") : $t("crash.restWorks") }}
        </p>
      </div>
      <div class="mt-4 flex flex-wrap gap-2">
        <Button v-if="again" class="pointer-coarse:h-11" @click="reload">
          {{ $t("action.reload") }}
        </Button>
        <Button
          v-else
          class="pointer-coarse:h-11"
          :aria-disabled="trying || undefined"
          @click="emit('retry')"
        >
          <Spinner v-if="trying" size="sm" />
          {{ $t("action.retry") }}
        </Button>
        <Button
          v-if="closable"
          variant="outline"
          class="pointer-coarse:h-11"
          @click="emit('close')"
        >
          {{ $t("action.close") }}
        </Button>
        <slot />
      </div>
      <MoreDetails class="mt-2">
        <p>{{ crashDetails(error) }}</p>
        <p>Baraza {{ version }}</p>
      </MoreDetails>
    </div>
  </section>
</template>
