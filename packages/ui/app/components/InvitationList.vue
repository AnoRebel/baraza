<script setup lang="ts">
import { Button } from "#layers/ui/app/components/ui/button";
import { dayOfMonth } from "#layers/ui/app/lib/dates";
import { nameAt } from "#layers/ui/app/lib/names";

/** Invitations already made, by whom and how often used, each with a way to cancel it. */
defineProps<{ invitations: ServerInvitation[] }>();
const emit = defineEmits<{ cancel: [invitation: ServerInvitation] }>();

const { $t, $getLocale } = useI18n();
const id = useId();
</script>

<template>
  <ul class="space-y-1">
    <li
      v-for="invitation in invitations"
      :key="invitation.id"
      class="flex items-center gap-3 rounded-lg px-2 py-2 transition-colors hover:bg-accent"
    >
      <span :id="`${id}-${invitation.id}`" class="min-w-0 flex-1">
        <span class="block text-sm wrap-anywhere">
          {{ $t("invitation.madeBy", { name: nameAt(invitation.createdBy) }) }}
          <span
            v-if="!invitation.usable"
            class="ml-1.5 rounded bg-muted px-1.5 py-0.5 text-[0.6875rem] text-muted-foreground"
          >
            {{ invitation.revokedAt ? $t("admin.withdrawn") : $t("admin.expired") }}
          </span>
        </span>
        <span class="block text-xs wrap-anywhere text-muted-foreground">
          <template v-if="invitation.boundTo">{{ invitation.boundTo }} · </template>
          <template v-if="invitation.maxUses">
            {{ $t("admin.usedOfTimes", { uses: invitation.uses, max: invitation.maxUses }) }}
          </template>
          <template v-else>{{ $t("admin.usedTimes", { uses: invitation.uses }) }}</template>
          · {{ dayOfMonth(invitation.createdAt, $getLocale()) }}
        </span>
      </span>
      <Button
        v-if="invitation.usable"
        variant="ghost"
        class="h-7 shrink-0 px-2 text-xs pointer-coarse:h-11"
        :aria-describedby="`${id}-${invitation.id}`"
        @click="emit('cancel', invitation)"
      >
        {{ $t("admin.withdraw") }}
      </Button>
    </li>
  </ul>
</template>
