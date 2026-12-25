import { test as base, expect, type BrowserContext } from "@playwright/test";

export { expect };

/**
 * Every spec runs under the content security policy of web/security-headers.conf
 * and fails if the browser blocked something, in any window it opened.
 */
export const test = base.extend<{ policyWatch: undefined }>({
  policyWatch: [
    async ({ browser }, use) => {
      const blocked: string[] = [];
      const watch = (context: BrowserContext) =>
        context.on("console", (message) => {
          if (/content security policy/i.test(message.text())) {
            blocked.push(message.text());
          }
        });
      const newContext = browser.newContext.bind(browser);
      browser.newContext = async (options) => {
        const context = await newContext(options);
        watch(context);
        return context;
      };
      await use(undefined);
      browser.newContext = newContext;
      expect(blocked).toEqual([]);
    },
    { auto: true },
  ],
});
