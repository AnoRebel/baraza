<script setup lang="ts">
import { useEventListener, useFileDialog } from "@vueuse/core";
import { Image as ImageIcon, QrCode as CodeIcon, X } from "lucide-vue-next";
import { FocusScope } from "reka-ui";

import { Button } from "#layers/ui/app/components/ui/button";
import { Field } from "#layers/ui/app/components/ui/field";
import { Input } from "#layers/ui/app/components/ui/input";
import { CouldNotLoad } from "#layers/ui/app/composables/useCodeReader";
import { readScanned, type Scanned } from "#layers/ui/app/lib/scanned";

/**
 * Reading a code with the camera, from a picture, or as a link.
 *
 * All of it happens on this device. What was read is kept only here, and is
 * gone with the dialog. The camera is on only while there is nothing read.
 */
const emit = defineEmits<{ close: [] }>();

const { $t, $ts } = useI18n();
const reader = useCodeReader();
const { user } = useAuth();
const { info } = useServerInfo();
const router = useRouter();

const panel = useTemplateRef<HTMLElement>("panel");
const video = useTemplateRef<HTMLVideoElement>("video");
const titleId = useId();
const opener = document.activeElement as HTMLElement | null;

/** How many seconds the camera has to show something, once it has been opened. */
const PICTURE_WITHIN = 5;

const found = ref<Scanned | null>(null);
const link = ref("");
/** Whether there is a camera to ask for, as there is not on a page without https. */
const mayLook = Boolean(navigator.mediaDevices?.getUserMedia);
/** What became of the camera. */
const camera = ref<"none" | "opening" | "on">(mayLook ? "opening" : "none");
const said = ref($ts("scan.without"));
/** What was wrong with a picture somebody chose. */
const problem = ref("");

const showingCode = ref(false);
const hasCode = computed(() =>
  Boolean(user.value && !user.value.guest && info.value?.canonicalAddress),
);

/** The one way the camera goes off, whatever turned it on. */
let ending = new AbortController();
function turnOff(why?: string) {
  ending.abort();
  camera.value = "none";
  said.value = $ts(why ?? "scan.without");
}

async function look() {
  if (!mayLook || found.value) return;
  ending.abort();
  const { signal } = (ending = new AbortController());
  camera.value = "opening";
  said.value = $ts("scan.opening");

  let stream: MediaStream;
  await nextTick();
  try {
    // The one at the back, on a phone that has two.
    stream = await navigator.mediaDevices.getUserMedia({ video: { facingMode: "environment" } });
  } catch (cause) {
    const refused = cause instanceof DOMException && cause.name === "NotAllowedError";
    if (!signal.aborted) turnOff(refused ? "scan.refused" : "scan.noCamera");
    return;
  }
  const stop = () => stream.getTracks().forEach((track) => track.stop());
  signal.addEventListener("abort", stop);
  // Closed while it was being allowed.
  if (signal.aborted || !video.value) return stop();

  const el = video.value;
  el.srcObject = stream;
  // Unplugged, or taken away by the system.
  for (const track of stream.getVideoTracks())
    track.addEventListener("ended", () => turnOff("scan.noCamera"), { signal });
  el.addEventListener(
    "loadeddata",
    () => {
      camera.value = "on";
      said.value = $ts("scan.aim");
    },
    { signal },
  );
  // WebKitGTK, which draws the desktop application on Linux, now and then never
  // begins on a stream it was given, and does once it is given it again.
  let waited = 0;
  const waiting = setInterval(() => {
    if (el.readyState >= 2) clearInterval(waiting);
    else if (++waited === PICTURE_WITHIN) turnOff("scan.noPicture");
    else el.srcObject = new MediaStream(stream.getTracks());
  }, 1000);
  signal.addEventListener("abort", () => clearInterval(waiting));
  el.play().catch(() => {});

  try {
    show(await reader.fromVideo(el, signal));
  } catch {
    if (!signal.aborted) turnOff("scan.couldNotLoad");
  }
}

function show(text: string) {
  turnOff();
  problem.value = "";
  link.value = "";
  found.value = readScanned(text);
}

const { open: choosePicture, onChange } = useFileDialog({
  accept: "image/*",
  multiple: false,
  reset: true,
});
onChange(async (files) => {
  const file = files?.[0];
  if (!file) return;
  problem.value = "";
  try {
    const text = await reader.fromPicture(file);
    // The camera may have seen one meanwhile, or somebody opened their own.
    if (found.value || showingCode.value) return;
    if (text === null) problem.value = $ts("scan.pictureHasNone");
    else show(text);
  } catch (cause) {
    if (found.value || showingCode.value) return;
    problem.value = $ts(
      cause instanceof CouldNotLoad ? "scan.couldNotLoad" : "scan.pictureNotOpened",
    );
  }
});

function readLink() {
  if (link.value.trim()) show(link.value);
}

/** From the beginning, for another code or for the camera another time. */
async function again() {
  found.value = null;
  await nextTick();
  panel.value?.focus();
  await look();
}

async function showCode(shown: boolean) {
  if (shown) turnOff();
  showingCode.value = shown;
  if (!shown) {
    await nextTick();
    await look();
  }
}

onMounted(look);
useEventListener(window, "pagehide", () => turnOff());
onBeforeUnmount(() => ending.abort());
onUnmounted(() => {
  // The list of commands is gone by now, and its field with it.
  const back = opener?.isConnected && opener !== document.body;
  (back ? opener : document.querySelector<HTMLElement>("[data-scan]"))?.focus();
});
// Another page, by whatever way somebody goes there, and before it has loaded.
onBeforeUnmount(router.beforeEach(() => emit("close")));
</script>

<template>
  <LazyMyCode v-if="showingCode" :open="true" @update:open="showCode(false)" />
  <Teleport v-else to="body">
    <!-- A modal backdrop. Escape, which does the same, is on the panel. -->
    <!-- eslint-disable-next-line vuejs-accessibility/no-static-element-interactions, vuejs-accessibility/click-events-have-key-events -->
    <div
      class="fixed inset-0 z-50 flex items-center justify-center bg-background/70 p-4 backdrop-blur-sm"
      @click.self="emit('close')"
    >
      <FocusScope
        as-child
        trapped
        loop
        @mount-auto-focus.prevent="panel?.focus()"
        @unmount-auto-focus.prevent
      >
        <!-- eslint-disable-next-line vuejs-accessibility/no-static-element-interactions -->
        <div
          ref="panel"
          class="max-h-[90dvh] w-[min(24rem,100%)] space-y-4 overflow-y-auto rounded-xl border border-border bg-card p-4 shadow-2xl outline-none"
          tabindex="-1"
          role="dialog"
          aria-modal="true"
          :aria-labelledby="titleId"
          @keydown.esc="emit('close')"
        >
          <div class="flex items-center gap-2">
            <h2 :id="titleId" class="min-w-0 flex-1 text-base font-semibold">
              {{ $t("scan.title") }}
            </h2>
            <Button
              variant="ghost"
              size="icon"
              class="size-11"
              :label="$ts('action.close')"
              @click="emit('close')"
            >
              <X class="size-4" aria-hidden="true" />
            </Button>
          </div>

          <ScannedResult v-if="found" :found="found" @close="emit('close')" @again="again" />
          <template v-else>
            <video
              v-if="camera !== 'none'"
              ref="video"
              class="aspect-square w-full rounded-lg bg-black object-cover"
              :aria-label="$ts('scan.view')"
              muted
              autoplay
              playsinline
            />
            <p role="status" class="text-sm text-pretty text-muted-foreground">{{ said }}</p>

            <Button
              v-if="mayLook && camera === 'none'"
              variant="outline"
              class="h-11 w-full"
              @click="again"
            >
              {{ $t("scan.tryCamera") }}
            </Button>
            <div class="flex flex-wrap gap-2">
              <Button variant="outline" class="h-11 flex-1 px-4" @click="choosePicture()">
                <ImageIcon class="size-4" aria-hidden="true" />
                {{ $t("scan.choosePicture") }}
              </Button>
              <Button
                v-if="hasCode"
                variant="outline"
                class="h-11 flex-1 px-4"
                @click="showCode(true)"
              >
                <CodeIcon class="size-4" aria-hidden="true" />
                {{ $t("code.myCode") }}
              </Button>
            </div>
            <p v-if="problem" role="alert" class="text-sm text-destructive">{{ problem }}</p>

            <form @submit.prevent="readLink">
              <Field :label="$ts('scan.pasteLink')">
                <template #default="{ id }">
                  <div class="flex gap-2">
                    <Input :id="id" v-model="link" class="h-11" autocomplete="off" />
                    <Button type="submit" class="h-11 shrink-0 px-4" :disabled="!link.trim()">
                      {{ $t("action.continue") }}
                    </Button>
                  </div>
                </template>
              </Field>
            </form>
          </template>
        </div>
      </FocusScope>
    </div>
  </Teleport>
</template>
