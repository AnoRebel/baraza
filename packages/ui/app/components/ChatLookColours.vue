<script setup lang="ts">
import { Check, Pipette } from "lucide-vue-next";

import { bubbleShades, CHAT_COLOURS } from "#layers/ui/app/lib/chat-look";

/**
 * One colour of somebody's own chats: eight ready-made, or any other.
 *
 * Each is shown as it will be drawn, in whichever of light and dark the page is
 * in, since a pale one is a darker shade of itself at night.
 */

const chosen = defineModel<string>({ required: true });
const props = defineProps<{
  /** The heading that says what is being coloured. */
  labelledby: string;
  /** The paler set, for behind the messages. */
  soft?: boolean;
  /** How the colour it has when none is chosen is drawn. Without it, one is always chosen. */
  usual?: string;
}>();
/** A colour being looked at while the picker is still open, and nothing once it is not. */
const emit = defineEmits<{ trying: [colour?: string] }>();

const { $ts } = useI18n();

function drawn(colour: string) {
  const { light, dark } = bubbleShades(colour)!;
  return {
    "--light": light.ground,
    "--on-light": light.text,
    "--dark": dark.ground,
    "--on-dark": dark.text,
  };
}

const ready = computed(() =>
  CHAT_COLOURS.map(({ name, bubble, soft }) => {
    const colour = props.soft ? soft : bubble;
    return { name, colour, style: drawn(colour) };
  }),
);

/** The colour in use where it is none of the ready-made, as the picker writes one. */
const other = computed(() => {
  if (!chosen.value || ready.value.some(({ colour }) => colour === chosen.value)) return undefined;
  const shades = bubbleShades(chosen.value);
  return shades ? { value: shades.light.ground, style: drawn(chosen.value) } : undefined;
});

/*
 * The picker opens on the colour in use, so that accepting it as it is, which a
 * browser says nothing about, changes nothing.
 */
const row = useTemplateRef<HTMLElement>("row");
const start = ref("#808080");
function begin() {
  emit("trying");
  const swatch = row.value?.querySelector("[aria-pressed='true'] > span");
  const draw = document.createElement("canvas").getContext("2d");
  if (chosen.value) start.value = chosen.value;
  else if (swatch && draw) {
    draw.fillStyle = getComputedStyle(swatch).backgroundColor;
    draw.fillRect(0, 0, 1, 1);
    const [r, g, b] = draw.getImageData(0, 0, 1, 1).data;
    start.value = `#${[r, g, b].map((part) => part!.toString(16).padStart(2, "0")).join("")}`;
  }
}

const place =
  "relative grid size-11 cursor-pointer place-items-center rounded-lg transition-colors hover:bg-accent focus-visible:ring-2 focus-visible:ring-ring focus-visible:outline-none has-focus-visible:ring-2 has-focus-visible:ring-ring";
const dot = "dot grid size-7 place-items-center rounded-full border";
</script>

<template>
  <div ref="row" class="flex flex-wrap" role="group" :aria-labelledby="labelledby">
    <button
      v-if="usual"
      type="button"
      :class="place"
      :aria-pressed="!chosen"
      :aria-label="$ts('chatLook.usual')"
      :title="$ts('chatLook.usual')"
      @click="chosen = ''"
    >
      <span :class="[dot, usual]">
        <Check v-if="!chosen" class="size-4" aria-hidden="true" />
      </span>
    </button>
    <button
      v-for="{ name, colour, style } in ready"
      :key="name"
      type="button"
      :class="place"
      :aria-pressed="chosen === colour"
      :aria-label="$ts(`projects.colour.${name}`)"
      :title="$ts(`projects.colour.${name}`)"
      @click="chosen = colour"
    >
      <span :class="[dot, 'own']" :style="style">
        <Check v-if="chosen === colour" class="size-4" aria-hidden="true" />
      </span>
    </button>
    <!-- The browser's own picker, which a phone and a keyboard know already. -->
    <span :class="place">
      <span :class="[dot, other ? 'own' : 'bg-background']" :style="other?.style">
        <component :is="other ? Check : Pipette" class="size-4" aria-hidden="true" />
      </span>
      <input
        type="color"
        class="absolute inset-0 size-full cursor-pointer opacity-0"
        :aria-label="$ts('chatLook.anyColour')"
        :title="$ts('chatLook.anyColour')"
        :value="other?.value ?? start"
        @pointerdown="begin"
        @focus="begin"
        @blur="emit('trying')"
        @input="emit('trying', ($event.target as HTMLInputElement).value)"
        @change="chosen = ($event.target as HTMLInputElement).value"
      />
    </span>
  </div>
</template>

<!-- Here rather than as utilities, which would be in everybody's first load. -->
<style scoped>
.dot {
  border-color: color-mix(in srgb, var(--foreground) 50%, transparent);
  /* A device's own set of colours would leave nothing to choose between. */
  forced-color-adjust: none;
}

.own {
  background: var(--light);
  color: var(--on-light);
}

:root:not(.light) .own {
  background: var(--dark);
  color: var(--on-dark);
}
</style>
