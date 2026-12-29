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
  /**
   * Leaves nothing in its place, and says so in a notice. Where that changes,
   * so does what stands there.
   */
  away?: boolean;
  /** Without the notice, where whoever hears @failed answers it at once. */
  quiet?: boolean;
  /** Leaves one line, for one of many. It is read in its place, and not announced. */
  line?: boolean;
  /**
   * What is inside is itself fetched when first wanted, so without its file
   * there is nothing. Elsewhere a missing file is a small part of something
   * that is still worth having, which stays.
   */
  fetched?: boolean;
  /**
   * Heard as @failed. With `away`, whoever opened it closes it, to be opened
   * again. It has to: a file that is still wanted would be asked for, fail to
   * come and be mentioned without end.
   */
  onFailed?: () => void;
  /** Heard as @retry before trying again, where what was drawn came from outside. */
  onRetry?: () => unknown;
  /** Heard as @close, where the panel can be put away. */
  onClose?: () => void;
}>();

const { $t, $ts } = useI18n();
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

/*
 * What is written inside is drawn by a component of its own. Drawn by this one
 * it would be this one's own error, and nobody hears their own.
 */
const Part = ({ draw }: { draw?: () => unknown }) => draw?.();
Part.props = ["draw"];

function clear() {
  failure.value = undefined;
  plain.value = false;
}
watch(
  () => props.reset,
  async () => {
    missed.value = 0;
    clear();
    await nextTick();
    if (!failure.value) told = false;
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
/*
 * Whether what nobody asked for has been mentioned. Once is enough, until it has
 * been drawn: failing after that it is another call or another file, which
 * nobody should miss. A file that is not there fails too late to tell.
 */
let told = false;
let toldOfFile = false;
async function leave(missing: boolean) {
  if (closed) return;
  // What nobody can close, nobody opened.
  if (!props.quiet && (props.onFailed || !(missing ? toldOfFile : told))) {
    if (missing) say($ts("crash.notFetched"));
    else if (props.onFailed) say($ts("crash.notOpened"));
    else say(`${$ts("crash.title")}. ${$ts("crash.restWorks")}`);
    if (missing) toldOfFile = true;
    else told = true;
  }
  if (!props.onFailed) return;
  closed = true;
  props.onFailed();
  await nextTick();
  clear();
  await nextTick();
  closed = false;
}

const trying = ref(false);
async function retry() {
  if (trying.value) return;
  trying.value = true;
  try {
    await props.onRetry?.();
  } catch (error) {
    console.error(error);
  }
  trying.value = false;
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
  <Part v-if="!failure || !up" :draw="$slots.default" />
  <p
    v-else-if="line"
    class="mx-auto w-fit px-1 py-1.5 text-center text-sm text-muted-foreground italic"
    data-on-ground
  >
    {{ $t("crash.message") }}
  </p>
  <!-- In both languages, since what failed may be what knows which one. -->
  <p v-else-if="plain && !away" role="alert" class="p-4 text-sm" v-bind="$attrs">
    Something went wrong here / <span lang="sw">Kuna hitilafu hapa</span>
    <button v-if="onClose" type="button" class="block underline" @click="onClose()">
      Close / <span lang="sw">Funga</span>
    </button>
  </p>
  <CrashPanel
    v-else-if="!away"
    ref="panel"
    v-bind="$attrs"
    :error="failure.error"
    :missing="failure.missing"
    :again="failure.missing && missed > 1"
    :closable="Boolean(onClose)"
    :trying="trying"
    @retry="retry"
    @close="onClose?.()"
  >
    <slot name="more" />
  </CrashPanel>
</template>
