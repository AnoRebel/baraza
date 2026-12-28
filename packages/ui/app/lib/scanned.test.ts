import { describe, expect, it } from "vitest";

import { readScanned } from "./scanned";

const secret = "wUvZ0a1b2c3d4e5f6g7h8i9j0k1l2m3n4o5p6q7r-_A";
const room = "0199f6f2-3c1e-7d5a-9a43-0d6d7b0f2c11";
const host = "chat.example.org";
const at = `https://${host}`;

describe("reading what a code holds", () => {
  it.each([
    ["a person", `${at}/u/neema.m-1`, { kind: "person", username: "neema.m-1" }],
    ["a channel", `${at}/rooms/${room}`, { kind: "channel", roomId: room }],
    ["an invitation", `${at}/invite/${secret}`, { kind: "invitation", secret }],
    ["a bare address", at, { kind: "baraza" }],
    ["a bare address with its slash", `${at}/`, { kind: "baraza" }],
  ])("knows %s", (_, text, expected) => {
    expect(readScanned(text)).toMatchObject({ ...expected, host });
  });

  it("leaves out what is around a link, and keeps its address as a browser reads it", () => {
    expect(readScanned(`\n ${"HTTPS://Chat.Example.org:443"}/u/neema `)).toEqual({
      kind: "person",
      host,
      username: "neema",
      url: `${at}/u/neema`,
    });
  });

  it.each(["localhost:8099", "127.0.0.1:8099", "[::1]:8099"])(
    "allows http on this computer: %s",
    (host) => {
      expect(readScanned(`http://${host}/u/neema`)).toMatchObject({ kind: "person", host });
    },
  );

  it("names the port, and a look-alike as it is", () => {
    expect(readScanned("https://chat.example.org:8443/u/neema")).toMatchObject({
      host: "chat.example.org:8443",
    });
    // The first letter is Cyrillic.
    expect(readScanned("https://сhat.example.org/u/neema")).toMatchObject({
      host: "xn--hat-3ed.example.org",
    });
    expect(readScanned("https://chat.example.org.evil.example/u/neema")).toMatchObject({
      host: "chat.example.org.evil.example",
    });
  });

  it.each([
    ["nothing", "  "],
    ["words", "Karibu kwetu"],
    ["no scheme", `${host}/u/neema`],
    ["a script", "javascript:alert(1)"],
    ["a script like a link", `javascript://${host}/u/neema`],
    ["data", "data:text/html,<script>alert(1)</script>"],
    ["another scheme", `ftp://${host}/u/neema`],
    ["http elsewhere", `http://${host}/u/neema`],
    ["http on a look-alike of this computer", "http://localhost.evil.example/u/neema"],
    ["user details", `https://${host}@evil.example/u/neema`],
    ["user details and a password", `https://neema:siri@${host}/u/neema`],
    ["empty user details", `https://@${host}/u/neema`],
    ["backslashes", `https:\\\\${host}\\u\\neema`],
    ["a backslash before another host", `https://evil.example\\@${host}/u/neema`],
    ["one slash", `https:/${host}/u/neema`],
    ["three slashes", `https:///${host}/u/neema`],
    ["a letter that only looks like one", `${at}/u/neema%E2%84%AA`],
    ["a line break inside", `https://${host}/u/nee\nma`],
    ["a tab inside", `https://chat.exa\tmple.org/u/neema`],
    ["a longer path", `${at}/u/neema/settings`],
    ["a longer invitation", `${at}/invite/${secret}/accept`],
    ["a path before it", `${at}/x/u/neema`],
    ["a way up", `${at}/u/../rooms/${room}`],
    ["an encoded way up", `${at}/u/%2e%2e`],
    ["an encoded slash", `${at}/u/neema%2Fsettings`],
    ["a broken encoding", `${at}/u/%zz`],
    ["a query", `${at}/u/neema?next=https://evil.example`],
    ["a fragment", `${at}/u/neema#x`],
    ["a bare address with a query", `${at}/?next=x`],
    ["another page", `${at}/settings`],
    ["a username nobody can have", `${at}/u/${"n".repeat(33)}`],
    ["a channel that is not one", `${at}/rooms/general`],
    ["a short secret", `${at}/invite/abc`],
    ["a secret with something else in it", `${at}/invite/${secret.slice(1)}!`],
    ["two links", `${at}/u/neema ${at}/u/amina`],
    ["a Wi-Fi code", "WIFI:S:Nyumbani;T:WPA;P:siri;;"],
  ])("takes %s as text", (_, text) => {
    expect(readScanned(text)).toEqual({ kind: "other", text });
  });

  it("takes something very long as text, whatever it begins with", () => {
    const text = `${at}/u/${"n".repeat(10_000)}`;
    expect(readScanned(text)).toEqual({ kind: "other", text });
    expect(readScanned(`${at}/${" ".repeat(10_000)}`).kind).toBe("other");
  });
});
