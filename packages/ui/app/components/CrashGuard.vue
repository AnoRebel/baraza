<script setup lang="ts">
import CrashPanel from "#layers/ui/app/components/CrashPanel.vue";
import { crashOf, crashedIn, focusLost } from "#layers/ui/app/lib/crash";

/**
 * Keeps a part that cannot be drawn from taking what is around it along.
 *
 * Nuxt's own boundary also replaces what is on the screen for an error in a
 * click or a watcher, which leaves everything drawn. This answers only for a
 * part that could not be set up, drawn or updated (see crashOf); every other
 * error goes on as if it were not here.
 *
 * What is given as a class goes on the panel, which stands where the part did.
 */
defineOptions({ inheritAttrs: false });

const props = defineProps<{
  /** Whatever this changes with has the part drawn anew, such as the address. */
  reset?: unknown;
  /** Leaves nothing in its place, and says so in a notice. */
  away?: boolean;
  /**
   * What is inside is itself fetched when first wanted, so without its file
   * there is nothing. Elsewhere a missing file is a small part of something
   * that is still worth having, which stays.
   */
  fetched?: boolean;
  /** Heard as @failed. With `away`, whoever opened it closes it, to be opened again. */
  onFailed?: () => void;
  /** Heard as @retry before trying again, where what was drawn came from outside. */
  onRetry?: () => unknown;
  /** Heard as @close, where the panel can be put away. */
  onClose?: () => void;
}>();

const { $ts } = useI18n();
const { say } = useNotice();

const failure = shallowRef<{ error: unknown; missing: boolean }>();
/** The panel failed as well, so only plain words are left. */
const plain = ref(false);
/** How often the file could not be fetched. */
const missed = ref(0);
/*
 * Whether what is around this is on the screen. Until then the part is only
 * left empty: what waits for the whole page to be ready would otherwise go on
 * waiting for what has been taken out of it, and the page would never open.
 */
const up = ref(false);
onMounted(() => (up.value = true));
const panel = useTemplateRef<{ $el: HTMLElement }>("panel");

function clear() {
  failure.value = undefined;
  plain.value = false;
}
watch(
  () => props.reset,
  () => {
    missed.value = 0;
    clear();
  },
);

onErrorCaptured((error, instance, info) => {
  const kind = crashOf(info);
  if (!kind) return;
  // Handling it here is also what keeps Vue from saying it.
  console.error(error);

  // One failure is often several errors, and only the first says why.
  if (failure.value) {
    if (crashedIn(instance, ({ type }) => type === CrashPanel)) plain.value = true;
    return false;
  }
  const missing = kind === "file";
  if (missing && !props.fetched && !props.away) {
    say($ts("crash.notFetched"));
    return false;
  }

  const held = !focusLost();
  failure.value = { error, missing };
  if (missing) missed.value++;
  if (props.away) void leave(missing);
  else {
    void nextTick(() => {
      props.onFailed?.();
      if (held && focusLost()) panel.value?.$el.focus();
    });
  }
  return false;
});

/** Whether it is being drawn again, closed: failing even so, it stays away. */
let closed = false;
async function leave(missing: boolean) {
  if (closed) return;
  // Nobody asked for what nobody can close, and it is tried again elsewhere.
  if (!missing || props.onFailed) say($ts(missing ? "crash.notFetched" : "crash.notOpened"));
  if (!props.onFailed) return;
  props.onFailed();
  await nextTick();
  closed = true;
  clear();
  await nextTick();
  closed = false;
}

async function retry() {
  await props.onRetry?.();
  const around = panel.value?.$el.parentElement;
  clear();
  await nextTick();
  if (!focusLost()) return;
  const to = panel.value?.$el ?? around;
  if (to && !to.hasAttribute("tabindex")) to.tabIndex = -1;
  to?.focus({ preventScroll: true });
}
</script>

<template>
  <slot v-if="!failure || !up" />
  <!-- In both languages, since what failed may be what knows which one. -->
  <p v-else-if="plain && !away" role="alert" class="p-4 text-sm" v-bind="$attrs">
    Something went wrong here / <span lang="sw">Kuna hitilafu hapa</span>
  </p>
  <CrashPanel
    v-else-if="!away"
    ref="panel"
    v-bind="$attrs"
    :error="failure.error"
    :missing="failure.missing"
    :again="failure.missing && missed > 1"
    :closable="Boolean(onClose)"
    @retry="retry"
    @close="onClose?.()"
  >
    <slot name="more" />
  </CrashPanel>
</template>
