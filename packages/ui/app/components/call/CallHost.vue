<script setup lang="ts">
import { PhoneOff } from "lucide-vue-next";
import { Button } from "#layers/ui/app/components/ui/button";

/**
 * Everything about calls that has to be there wherever somebody is.
 *
 * Loaded only on servers that offer calls. Holds the one live connection calls
 * need — rings arrive on it, and a call's negotiation travels on it — and shows
 * whoever is ringing and the call window. Pages only offer to start or join.
 */

const { $t } = useI18n();
const c = useCall();
// Listening for asks to control a shared screen, wherever somebody is.
useRemoteControl();

const live = useLiveConnection({
  onEvent: () => {},
  onResync: () => {},
  onCallState: (state) => c.onState(state),
  onCallSignal: (signal) => void c.onSignal(signal),
  onCallRing: (ring) => c.onRing(ring),
  onCallRingEnded: (call) => {
    c.onRingEnded(call);
    // For whatever else showed the ring, such as a browser's notification.
    window.dispatchEvent(new CustomEvent("baraza:ring-ended", { detail: call }));
  },
  onCallDeclined: (declined) => c.onDeclined(declined),
  onCallLobby: (lobby) => c.onLobby(lobby),
  onCallAdmitted: (use) => void c.onAdmitted(use),
  onCallTurnedAway: (use) => c.onTurnedAway(use),
  onCallReaction: (reaction) => c.onReaction(reaction),
});
c.setSignaller((call, to, body) => live.signal(call, to, body));

// Every call ringing at once, in one window: a stack of windows would be worse.
const ringing = computed(() => c.incoming.value);

// The ring goes as soon as it is answered, and the call window comes only when
// the microphone and the server have answered. Said on the page in between, so
// that nothing opens by itself over somebody on the way into a call.
const joining = computed(() => c.joining.value || c.waitingIn.value?.outcome === "waiting");
</script>

<template>
  <CrashGuard away :reset="ringing.length">
    <CallIncoming v-if="ringing.length" :rings="ringing" />
    <CallRecordingNotice v-if="c.recordingNotice.value" />
  </CrashGuard>
  <!-- The call itself is not the window's: it goes on, and can be left. -->
  <CrashGuard
    :away="!c.joined.value"
    :reset="c.roomId.value"
    class="fixed right-4 bottom-4 z-40 w-[min(24rem,calc(100vw-2rem))] rounded-xl border bg-background shadow-xl"
  >
    <CallWindow />
    <template #more>
      <Button variant="destructive" class="pointer-coarse:h-11" @click="c.leave()">
        <PhoneOff class="size-3.5" aria-hidden="true" />
        {{ $t("calls.leave") }}
      </Button>
      <!-- The window's own pictures of people are what plays their sound, so
           here it is played by the same, unseen. -->
      <!-- eslint-disable-next-line vuejs-accessibility/media-has-caption -->
      <video
        v-for="[person, stream] in c.remote.value"
        :key="person"
        :srcObject.prop="stream"
        :muted="c.onHold.value"
        autoplay
        playsinline
        class="invisible absolute size-px"
      />
    </template>
  </CrashGuard>
  <span v-if="joining" data-call-joining hidden />
</template>
