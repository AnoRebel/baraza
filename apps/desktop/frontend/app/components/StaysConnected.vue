<script setup lang="ts">
/**
 * Keeps the live connection for as long as somebody is signed in, whatever
 * page is open and with the window closed to the tray: system notifications are
 * raised from what arrives on it.
 */
useLiveConnection({ onEvent: () => {}, onResync: () => {} });
</script>

<template>
  <!-- Nothing to see. -->
  <span hidden />
</template>
