<script setup lang="ts">
import { AlertTriangle, Info } from "lucide-vue-next";
import { Button } from "#layers/ui/app/components/ui/button";

const { $t } = useI18n();

/**
 * Asks before something is destroyed.
 *
 * Only for what cannot be undone. A prompt on every action — including the
 * reversible ones — teaches people to dismiss prompts without reading them,
 * which is worse than no prompt at all, because then the one that mattered gets
 * dismissed too.
 *
 * The destructive button is not focused on open, and Enter does not activate
 * it. Someone reaching for a keyboard out of habit must not be able to destroy
 * something by reflex.
 */

const props = defineProps<{
  /** What is about to happen, e.g. "Delete this message?". */
  title: string;
  /** What will be lost. Shown verbatim, so the person recognises it. */
  detail?: string;
  /** What will happen, a line for each thing, where that takes more to say. */
  outcome?: string[];
  /** The wording on the destructive button, e.g. "Delete". Defaults to that. */
  confirmLabel?: string;
  /** Defaults to "Cancel". */
  cancelLabel?: string;
  /** Whether nothing is lost by saying yes, which is then not drawn in red. */
  harmless?: boolean;
  /** Why it could not be done, for a dialog that stays open to say so. */
  error?: string;
  /** Whether it is being done, when a second press is not a second request. */
  busy?: boolean;
  /**
   * Heard as @dismiss, where Escape or a press outside is not the answer the
   * cancel button gives. Without it, they are.
   */
  onDismiss?: () => void;
}>();

defineSlots<{
  /** What else the question needs: which things it is about, or a field. */
  default?: () => unknown;
}>();

const emit = defineEmits<{ confirm: []; cancel: [] }>();

// A component, not the element: the button inside it is what takes focus.
const cancelButton = ref<{ $el?: HTMLElement } | null>(null);

// Focus starts on cancel, which is both the safe default and what a plain
// Enter will therefore activate.
let opener: HTMLElement | null = null;
let overflow = "";
onMounted(async () => {
  await nextTick();
  // Once whatever menu this was chosen from has given the keyboard back.
  opener = document.activeElement as HTMLElement | null;
  overflow = document.body.style.overflow;
  cancelButton.value?.$el?.focus();
  document.body.style.overflow = "hidden";
});

// To what is under it, which may be a dialog of its own.
onBeforeUnmount(() => {
  document.body.style.overflow = overflow;
});
onUnmounted(() => opener?.focus?.({ preventScroll: true }));

const about = useId();

function confirm() {
  if (!props.busy) emit("confirm");
}

function dismiss() {
  if (props.onDismiss) props.onDismiss();
  else emit("cancel");
}

// Escape cancels, as everywhere else.
onKeyStroke("Escape", dismiss);
</script>

<template>
  <Teleport to="body">
    <div
      class="fixed inset-0 z-50 grid place-items-center bg-black/50 p-4 backdrop-blur-sm"
      role="dialog"
      aria-modal="true"
      :aria-label="props.title"
      :aria-describedby="about"
      @click.self="dismiss"
    >
      <div
        class="animate-in fade-in zoom-in-95 w-full max-w-sm rounded-xl border bg-surface p-5 shadow-lg duration-150"
      >
        <div class="flex gap-3">
          <span
            class="grid size-9 shrink-0 place-items-center rounded-lg"
            :class="
              props.harmless
                ? 'bg-muted text-muted-foreground'
                : 'bg-destructive/12 text-destructive'
            "
          >
            <component :is="props.harmless ? Info : AlertTriangle" class="size-4" />
          </span>

          <div :id="about" class="min-w-0 flex-1">
            <h2 class="text-sm font-semibold">{{ props.title }}</h2>
            <!-- Named rather than described: someone confirming a deletion
                 needs to see which thing they are about to lose. -->
            <p
              v-if="props.detail"
              class="mt-1 line-clamp-3 text-sm break-words text-muted-foreground"
            >
              {{ props.detail }}
            </p>
            <div v-if="props.outcome?.length" class="mt-1 space-y-1 text-sm">
              <p v-for="line in props.outcome" :key="line">{{ line }}</p>
            </div>
            <slot />
            <p v-if="props.error" class="mt-2 text-sm text-destructive" role="alert">
              {{ props.error }}
            </p>
          </div>
        </div>

        <!-- Cancel first in the source, so it is what Tab reaches first and
             what a reflexive Enter activates. -->
        <div class="mt-5 flex justify-end gap-2">
          <Button
            variant="outline"
            ref="cancelButton"
            class="pointer-coarse:h-11 pointer-coarse:px-4"
            @click="emit('cancel')"
          >
            {{ props.cancelLabel ?? $t("action.cancel") }}
          </Button>
          <Button
            :variant="props.harmless ? 'primary' : 'destructive'"
            class="pointer-coarse:h-11 pointer-coarse:px-4"
            :aria-disabled="props.busy || undefined"
            @click="confirm"
          >
            {{ props.confirmLabel ?? $t("action.delete") }}
          </Button>
        </div>
      </div>
    </div>
  </Teleport>
</template>
