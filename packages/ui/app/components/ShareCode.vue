<script setup lang="ts">
import { onKeyStroke } from "@vueuse/core";
import { Copy, Download, Share2, X } from "lucide-vue-next";
import { FocusScope } from "reka-ui";

import { Button } from "#layers/ui/app/components/ui/button";
import { QrCode } from "#layers/ui/app/components/ui/qr";
import { codePicture } from "#layers/ui/app/lib/share";

/**
 * A link shown as a code to scan, with its name in words, and the ways to pass
 * it on: copied, saved as a picture, or shared where the device can.
 */
const props = defineProps<{
  open: boolean;
  /** Whose or what it is, above the code and under it in the picture. */
  title: string;
  /** What scanning it does. */
  hint?: string;
  url: string;
  /** What the saved picture is called, with its ending. */
  fileName: string;
}>();
const emit = defineEmits<{ "update:open": [open: boolean] }>();

const { $t, $ts } = useI18n();
const save = useSaveFile();

const panel = useTemplateRef<HTMLElement>("panel");
const address = useTemplateRef<HTMLElement>("address");
const titleId = useId();
/** How the last press ended, where that is not plain to see. */
const said = ref("");
const canShare = typeof navigator.share === "function";

let closing = false;
function close() {
  closing = true;
  emit("update:open", false);
}

async function copy() {
  said.value = "";
  try {
    await navigator.clipboard.writeText(props.url);
    said.value = $ts("code.copied");
  } catch {
    // No clipboard here, or refused.
    if (address.value) getSelection()?.selectAllChildren(address.value);
    said.value = $ts("code.couldNotCopy");
  }
}

async function savePicture() {
  said.value = "";
  try {
    const code = panel.value!.querySelector<SVGSVGElement>("[data-code] svg")!;
    await save(await codePicture(code, props.title), props.fileName);
  } catch {
    said.value = $ts("code.couldNotSave");
  }
}

function share() {
  // Turned away from, or refused: the device has said so itself.
  navigator.share({ title: props.title, url: props.url }).catch(() => {});
}

onKeyStroke("Escape", (event) => {
  if (!props.open || event.repeat) return;
  event.preventDefault();
  close();
});
</script>

<template>
  <Teleport to="body">
    <Transition name="motion-fade" appear>
      <!-- A modal backdrop. Escape, which does the same, is handled above. -->
      <!-- eslint-disable-next-line vuejs-accessibility/no-static-element-interactions, vuejs-accessibility/click-events-have-key-events -->
      <div
        v-if="open"
        class="fixed inset-0 z-50 flex items-center justify-center bg-background/70 p-4 backdrop-blur-sm"
        @click.self="close"
      >
        <!-- The keyboard goes back to where it was on closing, and stays with
             whatever takes this one's place. -->
        <FocusScope
          as-child
          trapped
          loop
          @mount-auto-focus.prevent="panel?.focus()"
          @unmount-auto-focus="closing || $event.preventDefault()"
        >
          <div
            ref="panel"
            class="max-h-[90dvh] w-[min(24rem,100%)] space-y-4 overflow-y-auto rounded-xl border border-border bg-card p-4 text-center shadow-2xl outline-none"
            tabindex="-1"
            role="dialog"
            aria-modal="true"
            :aria-labelledby="titleId"
          >
            <div class="flex items-start gap-2">
              <h2
                :id="titleId"
                dir="auto"
                class="min-w-0 flex-1 py-2.5 pl-13 text-base font-semibold wrap-anywhere"
              >
                {{ title }}
              </h2>
              <Button
                variant="ghost"
                size="icon"
                class="size-11"
                :label="$ts('action.close')"
                @click="close"
              >
                <X class="size-4" aria-hidden="true" />
              </Button>
            </div>

            <div data-code class="mx-auto w-fit rounded-lg border bg-white p-1">
              <QrCode class="size-64!" :value="url" :label="$ts('code.of', { name: title })" />
            </div>

            <p v-if="hint" class="text-sm text-pretty text-muted-foreground">{{ hint }}</p>
            <p ref="address" class="text-xs break-all text-muted-foreground select-all">
              {{ url }}
            </p>

            <div class="flex flex-wrap justify-center gap-2">
              <Button class="h-11 px-4" @click="copy">
                <Copy class="size-4" aria-hidden="true" />
                {{ $t("code.copyLink") }}
              </Button>
              <Button variant="outline" class="h-11 px-4" @click="savePicture">
                <Download class="size-4" aria-hidden="true" />
                {{ $t("code.savePicture") }}
              </Button>
              <Button v-if="canShare" variant="outline" class="h-11 px-4" @click="share">
                <Share2 class="size-4" aria-hidden="true" />
                {{ $t("code.share") }}
              </Button>
            </div>
            <p role="status" class="min-h-5 text-sm">{{ said }}</p>
            <slot />
          </div>
        </FocusScope>
      </div>
    </Transition>
  </Teleport>
</template>
