<script setup lang="ts">
import { ImageDown } from "lucide-vue-next";

/** When photos and media download by themselves, on this device. */
const { $t } = useI18n();
const { choice } = useMediaLoading();
const { tells } = useConnection();

const options = ["always", "not-mobile", "never"] as const;

const name = useId();
const heading = useId();
const cannotTell = useId();
</script>

<template>
  <section :aria-labelledby="heading">
    <h2 :id="heading" class="flex items-center gap-1.5 text-sm font-semibold">
      <ImageDown class="size-4" aria-hidden="true" />
      {{ $t("mediaLoading.title") }}
    </h2>
    <p class="mt-1 text-xs text-muted-foreground">{{ $t("mediaLoading.hint") }}</p>

    <div class="mt-3 space-y-1" role="radiogroup" :aria-labelledby="heading">
      <label
        v-for="option in options"
        :key="option"
        class="flex min-h-11 cursor-pointer items-center gap-2 rounded-lg px-2 transition-colors hover:bg-accent"
      >
        <input
          v-model="choice"
          type="radio"
          :name="name"
          :value="option"
          class="cursor-pointer accent-primary"
          :aria-describedby="option === 'not-mobile' && !tells ? cannotTell : undefined"
        />
        <span class="text-sm font-medium">{{ $t(`mediaLoading.${option}`) }}</span>
      </label>
    </div>

    <p v-if="!tells" :id="cannotTell" class="mt-1 px-2 text-xs text-muted-foreground">
      {{ $t("mediaLoading.cannotTell") }}
    </p>
  </section>
</template>
