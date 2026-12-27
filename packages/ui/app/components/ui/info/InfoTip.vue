<script setup lang="ts">
import { Info } from "lucide-vue-next";
import { PopoverContent, PopoverPortal, PopoverRoot, PopoverTrigger } from "reka-ui";

import { Button } from "#layers/ui/app/components/ui/button";

/**
 * An ⓘ button that opens a short explanation.
 *
 * For what somebody may want to know and most do not need to: the line beside
 * it stays short. A popover rather than a tooltip, because a tooltip appears
 * on hover, which a finger cannot do. Focus goes into the explanation, so a
 * screen reader says it, and back to the button on closing.
 */
defineProps<{
  /** What it explains, as the button's name: "About this list". */
  label: string;
}>();

const explanation = useId();
const text = ref<HTMLElement | null>(null);

/*
 * Done here because the popover looks for a control to focus, and there is
 * none in a sentence: left to itself it leaves focus on the button, and a
 * screen reader says nothing.
 */
function moveInto(event: Event) {
  event.preventDefault();
  text.value?.closest<HTMLElement>('[role="dialog"]')?.focus({ preventScroll: true });
}
</script>

<template>
  <PopoverRoot>
    <PopoverTrigger as-child>
      <Button variant="ghost" size="icon" class="size-11 shrink-0" :label="label">
        <Info class="size-4" aria-hidden="true" />
      </Button>
    </PopoverTrigger>
    <PopoverPortal>
      <PopoverContent
        :aria-describedby="explanation"
        :collision-padding="8"
        class="animate-in fade-in z-50 max-w-72 rounded-md border border-border bg-surface-raised px-3 py-2 text-sm text-foreground shadow-lg outline-none"
        @open-auto-focus="moveInto"
      >
        <p ref="text" :id="explanation"><slot /></p>
      </PopoverContent>
    </PopoverPortal>
  </PopoverRoot>
</template>
