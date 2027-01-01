import { renewDevice } from "~/lib/registeredDevice";

/** Keeps this browser registered for whoever turned notifications on in it. */
export default defineNuxtPlugin(() => {
  if (!navigator.serviceWorker || !("PushManager" in window) || !("Notification" in window)) return;
  const { user } = useAuth();
  const api = useApi();

  watch(
    () => user.value?.id,
    async (person) => {
      if (!person || Notification.permission !== "granted") return;
      const registration = await navigator.serviceWorker.getRegistration();
      const subscription = await registration?.pushManager.getSubscription();
      if (subscription) await renewDevice(api, person, subscription);
    },
    { immediate: true },
  );
});
