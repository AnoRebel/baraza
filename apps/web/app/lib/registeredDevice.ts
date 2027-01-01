import { type ApiClient, isApiError } from "@baraza/types";

/*
 * Who turned notifications on in this browser, and the session the server said
 * that ends with. Kept so that the application can register the browser again
 * by itself for the same person once they have signed in again.
 */
const key = "baraza.notified";

interface Registered {
  person: string;
  session?: string;
}

function registered(): Registered | null {
  try {
    return JSON.parse(localStorage.getItem(key) ?? "null") as Registered | null;
  } catch {
    return null;
  }
}

/** Nobody is notified in this browser any more, or none that it knows of. */
export function forgetDevice() {
  try {
    localStorage.removeItem(key);
  } catch {
    // Storage that cannot be written to has kept nothing either.
  }
}

/** Tells the server where this browser is reached, for this person. */
export async function registerDevice(
  api: Pick<ApiClient, "post">,
  person: string,
  subscription: PushSubscription,
  renewing?: { renew: true; madeWith?: string },
) {
  const { endpoint, keys } = subscription.toJSON();
  const { session } = await api.post<{ session?: string }>("/api/me/push/subscriptions", {
    endpoint,
    keys,
    ...renewing,
  });
  try {
    localStorage.setItem(key, JSON.stringify({ person, session }));
  } catch {
    // Asked for again by whoever wants it, once this session has ended.
  }
}

/**
 * Registers this browser again for somebody who had turned notifications on in
 * it. A registration ends with the session it was made with, so this is done
 * whenever somebody is here. The server refuses where they have removed it.
 */
export async function renewDevice(
  api: Pick<ApiClient, "post">,
  person: string,
  subscription: PushSubscription,
) {
  const last = registered();
  const madeWith = last?.person === person ? last.session : undefined;
  try {
    await registerDevice(api, person, subscription, { renew: true, madeWith });
  } catch (cause) {
    // Anything else is asked again the next time the application opens.
    if (isApiError(cause) && cause.reason === "not_registered" && last?.person === person)
      forgetDevice();
  }
}
