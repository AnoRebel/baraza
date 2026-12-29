<script setup lang="ts">
import { PhoneOff } from "lucide-vue-next";
import { Button } from "#layers/ui/app/components/ui/button";

/**
 * Where calls are, in each layout, beside the page: a call goes on whatever
 * page somebody moves to.
 *
 * All of it is fetched on its own, and joining does not wait for it. Without
 * it somebody in a call would neither hear it nor know how to leave, so then
 * both are said here. What fails within the window is answered by the host.
 */
defineProps<{
  /** Says so though nobody is in a call yet, where there are no notices. */
  always?: boolean;
}>();

const { $t } = useI18n();
/** The conversation of the call somebody is in, as useCall keeps it. */
const room = useState<string | null>("call.room", () => null);

// Asked for only now, so that the layout does not carry all of it.
async function leave() {
  const { useCall } = await import("#layers/ui/app/composables/useCall");
  await useCall().leave();
}
</script>

<template>
  <CrashGuard
    :away="!always && !room"
    fetched
    class="fixed right-4 bottom-4 z-40 w-[min(24rem,calc(100vw-2rem))] rounded-xl border bg-background shadow-xl"
  >
    <LazyCallHost />
    <template #more>
      <Button v-if="room" variant="destructive" class="pointer-coarse:h-11" @click="leave">
        <PhoneOff class="size-3.5" aria-hidden="true" />
        {{ $t("calls.leave") }}
      </Button>
    </template>
  </CrashGuard>
</template>
