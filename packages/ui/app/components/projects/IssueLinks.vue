<script setup lang="ts">
import type { IssueFromMessage } from "@baraza/types";

const { $ts, $localeRoute: localeRoute } = useI18n();

/**
 * The issues a message became, shown under the message.
 *
 * Only the ones the reader may see — the server leaves the rest out — so a
 * message with nothing here may still have become an issue somewhere the
 * reader cannot look, and nothing here says so.
 */
const props = defineProps<{ issues: IssueFromMessage[] }>();
</script>

<template>
  <ul v-if="props.issues.length" class="mt-1.5 flex flex-wrap gap-1.5">
    <!-- Never wider than the message, which on a phone is narrower than the card. -->
    <li v-for="issue in props.issues" :key="issue.key" class="max-w-[min(18rem,100%)]">
      <NuxtLink
        :to="localeRoute({ name: 'issues-ref', params: { ref: issue.key } })"
        class="flex items-center gap-1.5 rounded-md border bg-surface px-1.5 py-0.5 text-[0.75rem] text-foreground transition-colors hover:bg-accent"
        :aria-label="
          $ts('projects.fromMessage.trackedAs', { issue: issue.key, title: issue.title })
        "
      >
        <Icon
          v-if="issue.completed"
          name="lucide:circle-check"
          class="size-3 shrink-0 text-success-text"
          aria-hidden="true"
        />
        <Icon
          v-else
          name="lucide:circle-dashed"
          class="size-3 shrink-0 text-muted-foreground"
          aria-hidden="true"
        />
        <span class="shrink-0 font-mono font-semibold whitespace-nowrap">{{ issue.key }}</span>
        <span class="truncate text-muted-foreground">{{ issue.title }}</span>
      </NuxtLink>
    </li>
  </ul>
</template>
