<script setup lang="ts">
import { isApiError } from "@baraza/types";
import { useForm } from "@tanstack/vue-form";
import type { AnyFieldApi } from "@tanstack/vue-form";
import * as v from "valibot";
import type { ComponentPublicInstance } from "vue";

import { Button } from "#layers/ui/app/components/ui/button";
import { Checkbox } from "#layers/ui/app/components/ui/checkbox";
import { Field } from "#layers/ui/app/components/ui/field";
import { Input } from "#layers/ui/app/components/ui/input";
import { Select } from "#layers/ui/app/components/ui/select";

/**
 * Creating a channel.
 *
 * A small, focused task, so it is a slide-over rather than a modal that dims
 * the whole application.
 *
 * Fetched when it is first opened and then kept: the form, its rules and the
 * list of lifetimes are more code than the rest of the layout that opens it.
 */

const open = defineModel<boolean>({ required: true });

const { $t, $ts, $localeRoute: localeRoute } = useI18n();
const roomsApi = useRooms();
const router = useRouter();
const refreshRooms = inject<() => Promise<void>>("refreshRooms", async () => {});

/*
 * A disposable chat, whose messages the server removes after a chosen time.
 *
 * The lifetime is fixed when the room is made and disclosed to everybody in
 * it, so nobody says anything under a different expectation. Offered as
 * presets rather than a number: somebody choosing this is thinking "a day",
 * not "86400 seconds".
 */

const lifetimeChoices = computed(() => [
  { seconds: 3600, label: $ts("channel.lifetime.hour") },
  { seconds: 86400, label: $ts("channel.lifetime.day") },
  { seconds: 604800, label: $ts("channel.lifetime.week") },
  { seconds: 2592000, label: $ts("channel.lifetime.month") },
]);
const slugInput = ref<ComponentPublicInstance | null>(null);
const createError = ref<string | null>(null);

/*
 * What a channel needs before it is worth asking the server for.
 *
 * The rule under the field said "Letters, digits, underscore, dot and hyphen"
 * and nothing checked it — the name became the channel's address, so a name
 * with a space in it was refused by the server after a round trip, with the
 * server's own vocabulary rather than the sentence already written above the
 * box.
 */
const channel = computed(() =>
  v.object({
    slug: v.pipe(
      v.string(),
      v.trim(),
      v.minLength(1, $ts("channel.needsName")),
      v.regex(/^[a-z0-9_.-]+$/i, $ts("channel.slugRule")),
    ),
    disposable: v.boolean(),
    lifetime: v.number(),
  }),
);

/** The first thing wrong with a field, once somebody has touched it. */
function firstError(field: AnyFieldApi): string | undefined {
  if (!field.state.meta.isTouched) return undefined;
  const [issue] = field.state.meta.errors;
  if (!issue) return undefined;
  return typeof issue === "string" ? issue : (issue as { message?: string }).message;
}

const createForm = useForm({
  defaultValues: { slug: "", disposable: false, lifetime: 86400 },
  validators: { onSubmit: channel.value },
  async onSubmit({ value }) {
    createError.value = null;
    try {
      const room = await roomsApi.create(
        value.disposable
          ? {
              slug: value.slug,
              name: value.slug,
              kind: "disposable",
              messageTtlSeconds: value.lifetime,
            }
          : { slug: value.slug, name: value.slug },
      );
      createForm.reset();
      open.value = false;
      await refreshRooms();
      await router.push(localeRoute({ name: "rooms-id", params: { id: room.id } }));
    } catch (cause) {
      // A refusal names the permission it wanted, which is precise but not a
      // sentence. Someone who cannot create channels needs to be told that,
      // rather than shown the server's vocabulary.
      createError.value = isApiError(cause)
        ? cause.requiredPermission
          ? $ts("channel.noPermission")
          : cause.message
        : $ts("channel.couldNotCreate");
    }
  },
});

// The field is a component, whose element is what takes the keyboard.
const focusName = () => (slugInput.value?.$el as HTMLElement | undefined)?.focus();
// The first time it is open already, by when it has been fetched.
onMounted(focusName);
watch(open, async (showing) => {
  if (!showing) return;
  await nextTick();
  focusName();
});
</script>

<template>
  <Transition name="motion-sheet" appear>
    <aside
      v-if="open"
      data-panel
      class="fixed inset-y-0 right-0 z-20 w-80 border-l bg-surface p-4 shadow-lg"
    >
      <createForm.Field name="disposable">
        <template #default="{ field: disposable }">
          <h2 class="text-sm font-semibold">
            {{ disposable.state.value ? $t("nav.newDisposableChat") : $t("nav.newChannel") }}
          </h2>
        </template>
      </createForm.Field>
      <p class="mt-1 text-xs text-muted-foreground">
        {{ $t("channel.nameBecomesAddress") }}
      </p>

      <form class="mt-4 space-y-3" @submit.prevent="createForm.handleSubmit()">
        <createForm.Field name="slug">
          <template #default="{ field }">
            <Field
              :label="$ts('channel.name')"
              :hint="$ts('channel.slugRule')"
              :error="firstError(field)"
            >
              <template #default="{ id, invalid, describedBy }">
                <Input
                  :id="id"
                  ref="slugInput"
                  :model-value="field.state.value"
                  :placeholder="$ts('channel.namePlaceholder')"
                  autocomplete="off"
                  :invalid="invalid"
                  :described-by="describedBy"
                  @update:model-value="field.handleChange($event)"
                  @blur="field.handleBlur"
                />
              </template>
            </Field>
          </template>
        </createForm.Field>

        <createForm.Field name="disposable">
          <template #default="{ field }">
            <label class="flex cursor-pointer items-start gap-2">
              <Checkbox
                class="mt-0.5"
                :model-value="field.state.value"
                @update:model-value="field.handleChange($event)"
              />
              <span class="min-w-0">
                <span class="block text-xs font-medium">{{ $t("channel.disposable") }}</span>
                <span class="block text-[0.6875rem] text-muted-foreground">
                  {{ $t("channel.disposableHint") }}
                </span>
              </span>
            </label>

            <div v-if="field.state.value" class="mt-3">
              <createForm.Field name="lifetime">
                <template #default="{ field: lifetime }">
                  <Field :label="$ts('channel.messagesLast')">
                    <template #default="{ id }">
                      <Select
                        :id="id"
                        :model-value="lifetime.state.value"
                        :label="$ts('channel.messagesLast')"
                        :options="
                          lifetimeChoices.map((choice) => ({
                            value: choice.seconds,
                            label: choice.label,
                          }))
                        "
                        @update:model-value="$event !== undefined && lifetime.handleChange($event)"
                      />
                    </template>
                  </Field>
                </template>
              </createForm.Field>
            </div>
          </template>
        </createForm.Field>

        <p v-if="createError" class="text-xs text-destructive" role="alert">
          {{ createError }}
        </p>

        <div class="flex gap-2">
          <Button type="submit">{{ $t("action.create") }}</Button>
          <Button variant="ghost" @click="open = false">{{ $t("action.cancel") }}</Button>
        </div>
      </form>
    </aside>
  </Transition>
</template>
