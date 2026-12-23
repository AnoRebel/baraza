<script setup lang="ts">
/*
 * The front page: every guide, grouped as the help centre groups them, with
 * the help centre's own names and one-line descriptions (lib/guides.ts).
 */
const appConfig = useAppConfig();
const { baraza } = appConfig as unknown as {
  baraza: {
    guides: { slug: string; group: string; title: string; description: string }[];
    groups: { id: string; title: string; description: string; icon: string }[];
  };
};
const { current } = useDocsVersions();

// The site's own name is the whole title here, rather than "… · Baraza docs".
useHead({ titleTemplate: "%s" });
useSeo({ title: "Baraza documentation", description: appConfig.seo.description, type: "website" });
useDocsSeo();

const groups = computed(() =>
  baraza.groups
    .map((group) => ({
      ...group,
      guides: baraza.guides.filter((guide) => guide.group === group.id),
    }))
    .filter((group) => group.guides.length),
);
</script>

<template>
  <UMain>
    <UPageHero
      title="Baraza documentation"
      description="Chat, projects, a directory and calls for any community, on a server it runs itself. Each server is a baraza, and barazas connect. These guides cover using it, hosting it and building on it."
      :ui="{ container: 'py-16 sm:py-20 lg:py-24' }"
      :links="[
        {
          label: 'Start using Baraza',
          to: '/using-baraza',
          icon: 'i-lucide-arrow-right',
          trailing: true,
        },
        { label: 'Host a server', to: '/hosting', color: 'neutral', variant: 'subtle' },
      ]"
    >
      <template #headline>
        <UBadge variant="subtle" color="neutral" class="font-mono"
          >{{ current.label }} · {{ current.version }}</UBadge
        >
      </template>
    </UPageHero>

    <UContainer class="pb-24 space-y-14">
      <p class="-mt-4 hidden lg:flex items-center justify-center gap-2 text-sm text-muted">
        <UKbd value="/" /> to search, <UKbd value="[" /> and <UKbd value="]" /> to move between
        guides, <UKbd value="D" /> for dark mode
      </p>
      <section
        v-for="(group, order) in groups"
        :key="group.id"
        :aria-labelledby="`group-${group.id}`"
        class="baraza-rise"
        :style="{ '--baraza-order': order }"
      >
        <div class="mb-5 flex items-start gap-3">
          <UIcon :name="group.icon" class="mt-1 size-5 text-primary shrink-0" />
          <div>
            <h2 :id="`group-${group.id}`" class="text-xl font-semibold text-highlighted">
              {{ group.title }}
            </h2>
            <p class="text-muted text-sm mt-1">{{ group.description }}</p>
          </div>
        </div>
        <UPageGrid>
          <UPageCard
            v-for="guide in group.guides"
            :key="guide.slug"
            :title="guide.title"
            :description="guide.description"
            :to="`/${guide.slug}`"
            variant="subtle"
            class="baraza-card"
          />
        </UPageGrid>
      </section>
    </UContainer>
  </UMain>
</template>
