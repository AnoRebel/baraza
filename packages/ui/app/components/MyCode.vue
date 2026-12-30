<script setup lang="ts">
import { nameOf } from "#layers/ui/app/lib/names";
import { linkHere } from "#layers/ui/app/lib/share";

/** The code that leads to the page about whoever is signed in. */
const open = defineModel<boolean>("open", { required: true });

const { $ts } = useI18n();
const { user } = useAuth();
const { info } = useServerInfo();
const url = computed(() =>
  user.value
    ? linkHere(info.value?.canonicalAddress, `/u/${encodeURIComponent(user.value.username)}`)
    : "",
);
</script>

<template>
  <ShareCode
    v-if="user && url"
    v-model:open="open"
    :title="nameOf(user)"
    :hint="$ts('code.hint')"
    :url="url"
    :file-name="`${user.username}.png`"
  />
</template>
