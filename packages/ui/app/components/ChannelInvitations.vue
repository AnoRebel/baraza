<script setup lang="ts">
import type { Room } from "@baraza/types";
import { X } from "lucide-vue-next";
import { FocusScope } from "reka-ui";

import { Button } from "#layers/ui/app/components/ui/button";
import { Field } from "#layers/ui/app/components/ui/field";
import { Select } from "#layers/ui/app/components/ui/select";
import { dayAndMonth } from "#layers/ui/app/lib/dates";
import { linkHere } from "#layers/ui/app/lib/share";

/**
 * A channel's code.
 *
 * A public channel's holds its own page, where anybody can join. A private
 * one's holds an invitation, made when asked for and shown that once: its
 * secret is kept nowhere but here, and only until the code is closed.
 */
const props = defineProps<{ room: Room }>();
const emit = defineEmits<{ close: [] }>();

const { $t, $ts, $getLocale } = useI18n();
const { info } = useServerInfo();
const invitations = useInvitations();

const isPublic = props.room.visibility === "public";
const page = computed(() => linkHere(info.value?.canonicalAddress, `/rooms/${props.room.id}`));

const panel = useTemplateRef<HTMLElement>("panel");
const titleId = useId();

/** In hours. Nought has no end. */
const lasting = ref(168);
const choices = [
  { value: 24, label: $ts("invitation.day") },
  { value: 168, label: $ts("invitation.week") },
  { value: 720, label: $ts("invitation.month") },
  { value: 0, label: $ts("invitation.noEnd") },
];
const joinUntil = (when?: string | number) =>
  when
    ? $ts("invitation.joinUntil", { when: dayAndMonth(when, $getLocale()) })
    : $ts("invitation.joinAlways");

const made = ref<ServerInvitation[]>([]);
/** Whether any can still be cancelled: one that stopped with its maker may work again. */
const cancellable = computed(() => made.value.some((each) => each.usable || each.makerStopped));
/** The one just made, while its code is shown. */
const issued = ref<ServerInvitation | null>(null);
const cancelling = ref<ServerInvitation | null>(null);
const busy = ref(false);
const error = ref("");

async function list() {
  try {
    made.value = await invitations.list(props.room.id);
  } catch {
    error.value = $ts("invitation.couldNotList");
  }
}
onMounted(() => {
  // A public one may have some from when it was private.
  if (!isPublic || props.room.mayInvite) void list();
});

/** One thing at a time, saying what went wrong with it. */
async function attempt(what: () => Promise<unknown>, failure: string) {
  if (busy.value) return;
  busy.value = true;
  error.value = "";
  try {
    await what();
    await list();
  } catch {
    error.value = failure;
  } finally {
    busy.value = false;
  }
}

const make = () =>
  attempt(async () => {
    issued.value = await invitations.issue(props.room.id, {
      expiresInHours: lasting.value || undefined,
    });
  }, $ts("invitation.couldNotMake"));

const confirmWithdrawal = () =>
  attempt(async () => {
    await invitations.revoke(cancelling.value!.id);
    cancelling.value = null;
  }, $ts("invitation.couldNotCancel"));

/** Asks before cancelling one, or with none goes back to them all. */
function askToCancel(invitation: ServerInvitation | null) {
  error.value = "";
  cancelling.value = invitation;
}
</script>

<template>
  <ConfirmDialog
    v-if="cancelling"
    :title="$ts('admin.withdrawThisInvitation')"
    :detail="$ts('admin.withdrawConsequenceHint')"
    :confirm-label="$ts('admin.withdraw')"
    :cancel-label="$ts('invitation.keep')"
    :error="error"
    :busy="busy"
    @cancel="askToCancel(null)"
    @confirm="confirmWithdrawal"
  />
  <ShareCode
    v-else-if="isPublic"
    :open="Boolean(page)"
    :title="room.name"
    :hint="$ts('code.channelHint')"
    :url="page"
    :file-name="`${room.slug}.png`"
    @update:open="emit('close')"
  >
    <p v-if="error" class="text-sm text-destructive" role="alert">{{ error }}</p>
    <section v-if="cancellable" class="border-t pt-3 text-start">
      <h3 class="text-sm font-semibold">{{ $t("invitation.made") }}</h3>
      <InvitationList class="mt-1" :invitations="made" @cancel="askToCancel" />
    </section>
  </ShareCode>
  <ShareCode
    v-else-if="issued?.url"
    open
    :title="room.name"
    :hint="`${joinUntil(issued.expiresAt)} ${$ts('invitation.shownOnce')}`"
    :url="issued.url"
    :file-name="`${room.slug}.png`"
    @update:open="issued = null"
  />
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
          class="max-h-[90dvh] w-[min(26rem,100%)] space-y-4 overflow-y-auto rounded-xl border border-border bg-card p-4 shadow-2xl outline-none"
          tabindex="-1"
          role="dialog"
          aria-modal="true"
          :aria-labelledby="titleId"
          @keydown.esc="emit('close')"
        >
          <div class="flex items-start gap-2">
            <div class="min-w-0 flex-1 py-2">
              <h2 :id="titleId" class="text-base font-semibold">
                {{ $t("invitation.withCode") }}
              </h2>
              <p dir="auto" class="text-sm wrap-anywhere text-muted-foreground">{{ room.name }}</p>
            </div>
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

          <form class="space-y-3" @submit.prevent="make">
            <Field :label="$ts('invitation.howLong')">
              <template #default="{ id }">
                <Select
                  :id="id"
                  v-model="lasting"
                  class="h-11"
                  :label="$ts('invitation.howLong')"
                  :options="choices"
                />
              </template>
            </Field>
            <p class="text-sm text-pretty text-muted-foreground">
              {{ joinUntil(lasting && Date.now() + lasting * 3_600_000) }}
            </p>
            <Button type="submit" class="h-11 w-full" :aria-disabled="busy || undefined">
              {{ $t("invitation.make") }}
            </Button>
          </form>
          <p v-if="error" class="text-sm text-destructive" role="alert">{{ error }}</p>

          <section v-if="made.length" class="border-t pt-3">
            <h3 class="text-sm font-semibold">{{ $t("invitation.made") }}</h3>
            <InvitationList class="mt-1" :invitations="made" @cancel="askToCancel" />
          </section>
        </div>
      </FocusScope>
    </div>
  </Teleport>
</template>
