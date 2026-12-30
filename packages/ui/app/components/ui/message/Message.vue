<script lang="ts" setup>
import type { HTMLAttributes } from "vue";
import { cn } from "#layers/ui/app/lib/utils";

/**
 * One message row: the message, with what is beside and under it.
 *
 * The reader's own messages go right, everyone else's left. Pointing anywhere
 * in the row shows the message's hover actions.
 */

interface Props {
  /** True when this message was written by the person reading it. */
  mine?: boolean;
  class?: HTMLAttributes["class"];
}

const props = defineProps<Props>();
</script>

<template>
  <div
    data-slot="message"
    :class="
      cn(
        // w-fit rather than w-full: a row stretched across the page puts the
        // hover controls at the far edge, yards from the message they act on.
        // Sizing to content keeps them beside the bubble — but max-w-full is
        // needed with it, or a long message would overflow the timeline
        // instead of wrapping.
        'group/row flex w-fit max-w-full',
        props.mine ? 'self-end' : 'self-start',
        props.class,
      )
    "
  >
    <slot />
  </div>
</template>
