<script setup lang="ts">
import { encode } from "uqr";

/**
 * A link or text drawn as a QR code, locally, as a square picture with a
 * spoken name.
 *
 * The value can be a secret, so it goes nowhere but into the drawing: it is
 * never logged, and never put in an attribute. `label` is what is read aloud,
 * and must not contain the value either.
 *
 * Black on white whatever the theme, with the edge of four squares the format
 * asks for. A reader needs that contrast and that margin, and a dark theme
 * that inverted either would draw a code nothing could scan.
 */
const props = defineProps<{ value: string; label: string }>();

const BORDER = 4;

/** The drawing as one path, or null where the value is too long to fit. */
const drawing = computed(() => {
  try {
    const { data, size } = encode(props.value, { ecc: "M", border: BORDER });
    let path = "";
    data.forEach((row, y) => {
      // One rectangle per run of dark squares, not one per square.
      for (let x = 0; x < size; x++) {
        if (!row[x]) continue;
        let end = x;
        while (row[end + 1]) end++;
        path += `M${x} ${y}h${end - x + 1}v1h-${end - x + 1}z`;
        x = end;
      }
    });
    return { size, path };
  } catch {
    // Too long for any code. Nothing is drawn; whatever sits beside it, such as
    // the text to type, is still there.
    return null;
  }
});
</script>

<template>
  <svg
    v-if="drawing"
    role="img"
    :aria-label="label"
    :viewBox="`0 0 ${drawing.size} ${drawing.size}`"
    shape-rendering="crispEdges"
    class="aspect-square size-48 max-w-full"
  >
    <rect :width="drawing.size" :height="drawing.size" fill="#fff" />
    <path :d="drawing.path" fill="#000" />
  </svg>
</template>
