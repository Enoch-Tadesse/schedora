import { RuleTester } from "eslint";
import { describe, it } from "vitest";

import { messageCatalogRule } from "./message-catalog.js";

RuleTester.describe = describe;
RuleTester.it = it;
RuleTester.itOnly = it.only;

const tester = new RuleTester({ languageOptions: { ecmaVersion: 2022, sourceType: "module" } });

// S03-AC3: the message lint fails on a catalog entry with an exclamation mark.
tester.run("schedora/message-catalog", messageCatalogRule, {
  valid: [
    { code: 'export const messages = { saved: "Saved" };' },
    { code: 'export const messages = { offline: "You\'re offline. Changes are turned off." };' },
    { code: 'export const messages = { brand: "A new version of Schedora is available." };' },
    { code: 'export const messages = { id: "Request ID for support" };' },
    { code: 'export const messages = { limit: "Too many attempts. Try again in {seconds} seconds." };' },
    { code: 'export const messages = { more: "and {count} more" };' },
    { code: 'export const messages = { planned: "{name} is not available yet." };' },
    { code: 'export const messages = { check: "Check My bookings before trying again." };' },
  ],
  invalid: [
    {
      code: 'export const messages = { check: "Check My account before trying again." };',
      errors: [{ messageId: "title-case" }],
    },
    {
      code: 'export const messages = { saved: "Saved!" };',
      errors: [{ messageId: "exclamation" }],
    },
    {
      code: 'export const messages = { welcome: "Welcome to Schedora!" };',
      errors: [{ messageId: "exclamation" }],
    },
    {
      code: 'export const messages = { title: "My Bookings" };',
      errors: [{ messageId: "title-case" }],
    },
    {
      code: 'export const messages = { start: "saved" };',
      errors: [{ messageId: "lowercase-start" }],
    },
    {
      code: 'export const messages = { second: "Saved. Your Changes are live." };',
      errors: [{ messageId: "title-case" }],
    },
  ],
});
