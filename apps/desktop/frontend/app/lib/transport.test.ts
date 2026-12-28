import { createApiClient } from "@baraza/types";
import { expect, it } from "vitest";

import { createWailsTransport } from "./transport";

/* What is said where nothing was sent on to the address a baraza leads to. */

const asking = (to: string, exposed: boolean) =>
  createApiClient(
    createWailsTransport(
      { Send: async () => ({ ok: false, status: 308, leads: { from: "b.example", to, exposed } }) },
      (key, values) => `${key} ${values.host} ${values.other}`,
    ),
  ).post("/api/auth/signin", {});

it.each([
  ["https://www.b.example", false, "desktop.leadsElsewhere b.example www.b.example"],
  // The same host, so the difference has to be seen.
  ["http://b.example", true, "desktop.leadsUnencrypted b.example http://b.example"],
])("says that it leads to %s", async (to, exposed, message) => {
  await expect(asking(to, exposed)).rejects.toMatchObject({ code: "unavailable", message });
});
