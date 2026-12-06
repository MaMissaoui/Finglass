import { expect, test, type Page } from '@playwright/test';
import { mkdir } from 'node:fs/promises';
import path from 'node:path';

const screenshotDir = process.env.FINGLASS_SCREENSHOTS
  ? path.resolve(process.env.FINGLASS_SCREENSHOTS)
  : path.resolve('test-results/screenshots');

type MockDebug = {
  accountsStateCalls: number;
  bankingStateCalls: number;
  bankingPromptCalls: number;
  bankingPromptId: () => number;
  bankingAnswerPin: (id: number, pin: string) => void;
  bankingAnswerTan: (id: number, tan: string) => void;
  bankingAnswerChoice: (id: number, choice: string) => void;
  bankingAnswerDecoupled: (id: number, confirmed: boolean) => void;
};

type Watcher = {
  problems: string[];
  consoleText: string[];
  csp: () => Promise<string[]>;
};

async function watch(page: Page): Promise<Watcher> {
  const problems: string[] = [];
  const consoleText: string[] = [];

  await page.addInitScript(() => {
    const target = window as unknown as { __cspViolations: string[] };
    target.__cspViolations = [];
    document.addEventListener('securitypolicyviolation', (event) => {
      target.__cspViolations.push(
        `${event.violatedDirective} blocked ${event.blockedURI} (${event.sourceFile}:${event.lineNumber})`,
      );
    });
  });

  page.on('console', (message) => {
    consoleText.push(message.text());
    if (message.type() !== 'error') {
      return;
    }
    // Browsers ignore frame-ancestors in a meta CSP and say so on the
    // console. The spec fixes the meta policy, so this one browser notice is
    // expected and not an application error.
    if (
      message.text() ===
      "The Content Security Policy directive 'frame-ancestors' is ignored when delivered via an HTML meta element."
    ) {
      return;
    }
    problems.push(`console: ${message.text()}`);
  });
  page.on('pageerror', (error) => {
    problems.push(`pageerror: ${error.message}`);
  });

  return {
    problems,
    consoleText,
    csp: () =>
      page.evaluate(() => (window as unknown as { __cspViolations: string[] }).__cspViolations),
  };
}

async function goto(
  page: Page,
  scenario: string,
  width = 1100,
  height = 720,
  colorScheme: 'light' | 'dark' = 'light',
): Promise<void> {
  await page.setViewportSize({ width, height });
  await page.emulateMedia({ colorScheme });
  await page.goto(`/?scenario=${scenario}`);
  await expect(page.locator('#app > *').first()).toBeVisible();
  await page.evaluate(async () => {
    await document.fonts.ready;
  });
}

async function shot(page: Page, name: string): Promise<void> {
  await mkdir(screenshotDir, { recursive: true });
  await page.evaluate(() => {
    const active = document.activeElement;
    if (active instanceof HTMLElement) {
      active.blur();
    }
  });
  await page.screenshot({
    path: path.join(screenshotDir, `${name}.png`),
    caret: 'initial',
    animations: 'disabled',
  });
}

async function expectClean(watcher: Watcher): Promise<void> {
  expect(await watcher.csp()).toEqual([]);
  expect(watcher.problems).toEqual([]);
}

function prompt(page: Page) {
  return page.getByTestId('banking-prompt');
}

function sparkasse(page: Page) {
  return page.getByTestId('bank-card-2');
}

async function mockDebug(page: Page): Promise<MockDebug> {
  const debug = await page.evaluate(
    () => (window as unknown as { __finglassMock?: unknown }).__finglassMock,
  );
  return debug as MockDebug;
}

async function currentPromptId(page: Page): Promise<number> {
  return page.evaluate(
    () =>
      (window as unknown as { __finglassMock?: MockDebug }).__finglassMock?.bankingPromptId() ?? 0,
  );
}

async function assertSecretGone(page: Page, secret: string): Promise<void> {
  const seen = await page.evaluate(() => {
    const values = Array.from(document.querySelectorAll('input, textarea')).map(
      (field) => (field as HTMLInputElement | HTMLTextAreaElement).value,
    );
    const storage: Record<string, string> = {};
    for (let index = 0; index < localStorage.length; index += 1) {
      const key = localStorage.key(index) ?? '';
      storage[`local:${key}`] = localStorage.getItem(key) ?? '';
    }
    for (let index = 0; index < sessionStorage.length; index += 1) {
      const key = sessionStorage.key(index) ?? '';
      storage[`session:${key}`] = sessionStorage.getItem(key) ?? '';
    }
    return {
      values,
      storage: JSON.stringify(storage),
      url: location.href,
      dom: document.documentElement.outerHTML,
    };
  });
  expect(seen.values.join('\u0000')).not.toContain(secret);
  expect(seen.storage).not.toContain(secret);
  expect(seen.url).not.toContain(secret);
  expect(seen.dom).not.toContain(secret);
}

async function startSync(page: Page): Promise<void> {
  await sparkasse(page).getByRole('button', { name: 'Sync now', exact: true }).click();
  await expect(prompt(page)).toBeVisible();
}

async function answerPin(page: Page, pin: string, button = 'Send PIN'): Promise<void> {
  const dialog = prompt(page);
  await dialog.getByRole('textbox', { name: 'PIN', exact: true }).fill(pin);
  await dialog.getByRole('button', { name: button, exact: true }).click();
}

async function answerProductID(page: Page, productID: string): Promise<void> {
  const dialog = prompt(page);
  await dialog.getByRole('textbox', { name: 'Product id', exact: true }).fill(productID);
  await dialog.getByRole('button', { name: 'Continue', exact: true }).click();
}

async function openTestConnection(page: Page): Promise<void> {
  await sparkasse(page)
    .locator('.bank-head')
    .getByRole('button', { name: 'More', exact: true })
    .click();
  await sparkasse(page).getByRole('menuitem', { name: 'Test connection', exact: true }).click();
  await expect(prompt(page)).toBeVisible();
}

function connectionPanel(page: Page) {
  return sparkasse(page).getByTestId('connection-test-2');
}

async function runConnectionTest(
  page: Page,
  productID = 'INVENTED-PRODUCT-ID',
  pin = 'INVENTED-PIN-2468',
): Promise<void> {
  await openTestConnection(page);
  await expect(
    prompt(page).getByRole('heading', { name: 'FinTS product id', exact: true }),
  ).toBeVisible();
  await answerProductID(page, productID);
  await expect(
    prompt(page).getByRole('heading', { name: 'PIN for Sparkasse', exact: true }),
  ).toBeVisible();
  await expect(prompt(page).getByText('Remember PIN for syncs')).toHaveCount(0);
  await answerPin(page, pin);
  await expect(connectionPanel(page)).toBeVisible();
}

async function answerChoice(page: Page, label: string, button = 'Use selection'): Promise<void> {
  const dialog = prompt(page);
  await dialog.getByRole('radio', { name: label, exact: true }).click();
  await dialog.getByRole('button', { name: button, exact: true }).click();
}

async function answerTan(page: Page, tan: string, button = 'Confirm TAN'): Promise<void> {
  const dialog = prompt(page);
  await dialog.getByRole('textbox', { name: 'TAN', exact: true }).fill(tan);
  await dialog.getByRole('button', { name: button, exact: true }).click();
}

async function answerDecoupled(page: Page): Promise<void> {
  await prompt(page).getByRole('button', { name: 'I confirmed it' }).click();
}

test('the banking reference screenshots', async ({ page }) => {
  test.setTimeout(120_000);
  await goto(page, 'accounts-add-online-bank');
  await expect(
    page.getByTestId('accounts-dialog').getByRole('heading', { name: 'Add bank' }),
  ).toBeVisible();
  await page.getByRole('radio', { name: 'Online banking (FinTS)' }).click();
  await shot(page, 'accounts-add-online-bank-en');

  await goto(page, 'accounts-add-online-bank-search');
  await page.getByRole('radio', { name: 'Online banking (FinTS)' }).click();
  const dialog = page.getByTestId('accounts-dialog');
  await dialog.getByLabel('Search bank: name, BLZ, BIC or IBAN').fill('hypo');
  await expect(dialog.getByText('Rheintal Hypobank')).toBeVisible();
  await shot(page, 'accounts-add-online-bank-search-en');

  await goto(page, 'accounts-add-online-bank-central-note');
  await page.getByRole('radio', { name: 'Online banking (FinTS)' }).click();
  const central = page.getByTestId('accounts-dialog');
  await central.getByLabel('Search bank: name, BLZ, BIC or IBAN').fill('hypo');
  await central.getByRole('button', { name: /Rheintal Hypobank/u }).click();
  await central.getByLabel('Search bank: name, BLZ, BIC or IBAN').fill('');
  await expect(central.getByLabel('BLZ (8 digits)')).toHaveValue('70020270');
  await expect(
    central.getByText("This bank's online banking uses bank code 70020270"),
  ).toBeVisible();
  await central.evaluate((dialog) => {
    dialog.scrollTop = 0;
  });
  await shot(page, 'accounts-add-online-bank-central-note-en');

  await goto(page, 'accounts-add-online-bank-no-match-de-dark', 1100, 720, 'dark');
  await page.getByRole('radio', { name: 'Online-Banking (FinTS)' }).click();
  const german = page.getByTestId('accounts-dialog');
  await german.getByLabel('Bank suchen: Name, BLZ, BIC oder IBAN').fill('zzzzzz');
  await expect(german.getByText('Keine Bank gefunden – Daten unten eingeben')).toBeVisible();
  await shot(page, 'accounts-add-online-bank-no-match-de-dark');

  await goto(page, 'accounts-bank-menu-en-light', 1100, 900);
  await sparkasse(page).locator('.bank-head').getByRole('button', { name: 'More' }).click();
  await expect(sparkasse(page).getByRole('menu')).toBeVisible();
  await shot(page, 'accounts-bank-menu-en-light');

  await goto(page, 'accounts-bank-menu-de-dark', 1100, 900, 'dark');
  await sparkasse(page).locator('.bank-head').getByRole('button', { name: 'Mehr' }).click();
  await expect(sparkasse(page).getByRole('menu')).toBeVisible();
  await shot(page, 'accounts-bank-menu-de-dark');

  await goto(page, 'accounts', 1100, 900);
  await openTestConnection(page);
  await expect(
    prompt(page).getByRole('heading', { name: 'FinTS product id', exact: true }),
  ).toBeVisible();
  await shot(page, 'accounts-test-connection-product-id-en');

  await answerProductID(page, 'INVENTED-PRODUCT-ID');
  await answerPin(page, 'INVENTED-PIN-2468');
  await expect(connectionPanel(page)).toContainText('Connection works.');
  await shot(page, 'accounts-test-connection-go-en-light');

  await goto(page, 'accounts-test-connection-en-dark', 1100, 900, 'dark');
  await runConnectionTest(page);
  await expect(connectionPanel(page)).toContainText('Connection works.');
  await shot(page, 'accounts-test-connection-go-en-dark');

  await goto(page, 'accounts-test-connection-nogo-en-light', 1100, 900);
  await runConnectionTest(page);
  await expect(connectionPanel(page)).toContainText('9942');
  await shot(page, 'accounts-test-connection-nogo-en-light');

  await goto(page, 'accounts-test-connection-nogo-en-dark', 1100, 900, 'dark');
  await runConnectionTest(page);
  await expect(connectionPanel(page)).toContainText('9942');
  await shot(page, 'accounts-test-connection-nogo-en-dark');

  await goto(page, 'accounts-test-saved-pin', 1100, 900);
  await sparkasse(page)
    .locator('.bank-head')
    .getByRole('button', { name: 'More', exact: true })
    .click();
  await sparkasse(page).getByRole('menuitem', { name: 'Test connection', exact: true }).click();
  await expect(connectionPanel(page)).toContainText('Used the saved PIN.');
  await shot(page, 'accounts-test-saved-pin-en');

  await goto(page, 'accounts-test-saved-pin-rejected-de', 1100, 900);
  await sparkasse(page)
    .locator('.bank-head')
    .getByRole('button', { name: 'Mehr', exact: true })
    .click();
  await sparkasse(page).getByRole('menuitem', { name: 'Verbindung testen', exact: true }).click();
  await expect(connectionPanel(page)).toContainText('Gespeicherte PIN verwendet.');
  await expect(connectionPanel(page)).toContainText(
    'Die Bank hat die gespeicherte PIN abgelehnt; sie wurde gelöscht.',
  );
  await shot(page, 'accounts-test-saved-pin-rejected-de');

  await goto(page, 'accounts-connection');
  await expect(
    page.getByTestId('accounts-dialog').getByRole('heading', {
      name: 'Online banking for Sparkasse',
    }),
  ).toBeVisible();
  await shot(page, 'accounts-connection-en');

  await goto(page, 'accounts-history');
  await expect(
    page.getByTestId('accounts-dialog').getByRole('heading', {
      name: 'Fetch history for Sparkasse',
    }),
  ).toBeVisible();
  await shot(page, 'accounts-history-en');

  await goto(page, 'accounts-sync-all');
  await expect(page.getByRole('button', { name: 'Add bank', exact: true })).toBeDisabled();
  await shot(page, 'accounts-sync-all-en');

  await goto(page, 'accounts-sync-per-bank', 1100, 900);
  await expect(page.getByTestId('bank-status-2')).toContainText(
    'Ready to sync · tested 14.11.2026',
  );
  await expect(
    page.getByTestId('bank-status-2').getByRole('button', { name: 'Sync now', exact: true }),
  ).toBeEnabled();
  await expect(page.getByTestId('bank-status-3')).toContainText('Run Test connection first');
  await expect(
    page.getByTestId('bank-status-3').getByRole('button', {
      name: 'Test connection',
      exact: true,
    }),
  ).toBeEnabled();
  await expect(page.getByTestId('bank-status-4')).toContainText(
    'Not in Sync all · tested 14.11.2026',
  );
  await expect(
    page.getByTestId('bank-status-4').getByRole('button', { name: 'Sync now', exact: true }),
  ).toBeEnabled();
  await expect(
    page.getByText(/skipped because its last Test connection was not GO/u),
  ).toBeVisible();
  await shot(page, 'accounts-sync-per-bank-en');

  await goto(page, 'accounts-syncing');
  await expect(sparkasse(page).getByText('Connecting…')).toBeVisible();
  await shot(page, 'accounts-syncing-en');

  await goto(page, 'accounts-pin');
  await expect(prompt(page).getByRole('heading', { name: 'PIN for Sparkasse' })).toBeVisible();
  await shot(page, 'accounts-pin-en');

  await goto(page, 'accounts-pin-remember');
  await expect(prompt(page).getByText('Remember PIN for syncs')).toBeVisible();
  await shot(page, 'accounts-pin-remember-en');

  await goto(page, 'accounts-tan-method');
  await expect(prompt(page).getByRole('heading', { name: 'Choose TAN procedure' })).toBeVisible();
  await shot(page, 'accounts-tan-method-en');

  await goto(page, 'accounts-tan-photo');
  await expect(prompt(page).getByRole('heading', { name: 'TAN required' })).toBeVisible();
  await shot(page, 'accounts-tan-photo-en');

  await goto(page, 'accounts-decoupled');
  await expect(
    prompt(page).getByRole('heading', { name: 'Confirm in your banking app' }),
  ).toBeVisible();
  await shot(page, 'accounts-decoupled-en');
});

test('each banking prompt names its action', async ({ page }) => {
  await goto(page, 'accounts-pin');
  const sendPin = prompt(page).getByRole('button', { name: 'Send PIN', exact: true });
  await expect(sendPin).toBeVisible();
  await expect(sendPin).toBeDisabled();

  await goto(page, 'accounts-tan-text');
  const confirmTan = prompt(page).getByRole('button', { name: 'Confirm TAN', exact: true });
  await expect(confirmTan).toBeVisible();
  await expect(confirmTan).toBeDisabled();

  await goto(page, 'accounts');
  await openTestConnection(page);
  await expect(prompt(page).getByRole('button', { name: 'Continue', exact: true })).toBeVisible();
});

test('the TAN procedure prompt is a radio group', async ({ page }) => {
  await goto(page, 'accounts-tan-method');
  const dialog = prompt(page);
  const group = dialog.getByRole('radiogroup', { name: 'Choose TAN procedure', exact: true });
  await expect(group).toBeVisible();

  const choices = group.getByRole('radio');
  await expect(choices).toHaveCount(2);
  const use = dialog.getByRole('button', { name: 'Use selection', exact: true });
  await expect(use).toBeDisabled();
  await expect(choices.nth(0)).toHaveAttribute('aria-checked', 'false');
  await expect(choices.nth(1)).toHaveAttribute('aria-checked', 'false');

  await choices.nth(0).click();
  await expect(choices.nth(0)).toHaveAttribute('aria-checked', 'true');
  await expect(choices.nth(1)).toHaveAttribute('aria-checked', 'false');
  await expect(use).toBeEnabled();

  await choices.nth(0).press('ArrowDown');
  await expect(choices.nth(0)).toHaveAttribute('aria-checked', 'false');
  await expect(choices.nth(1)).toHaveAttribute('aria-checked', 'true');
});

test('the page pulls the banking state and prompt on mount', async ({ page }) => {
  await goto(page, 'accounts-no-sync');
  await expect(page.getByText("Online sync isn't available in Finglass yet.")).toBeVisible();
  const debug = await mockDebug(page);
  expect(debug.bankingStateCalls).toBeGreaterThanOrEqual(1);
  expect(debug.bankingPromptCalls).toBeGreaterThanOrEqual(1);
});

test('the scripted sync walks through every prompt', async ({ page }) => {
  const watcher = await watch(page);
  await goto(page, 'banking-walkthrough');

  await startSync(page);
  await expect(page.getByTestId('bank-status-2')).toHaveCount(0);
  const pinID = await currentPromptId(page);
  expect(pinID).toBeGreaterThan(0);
  await expect(prompt(page).getByRole('heading', { name: 'PIN for Sparkasse' })).toBeVisible();
  await answerPin(page, 'S3cret-PIN-9931');
  await assertSecretGone(page, 'S3cret-PIN-9931');

  await expect(prompt(page).getByRole('heading', { name: 'Choose TAN procedure' })).toBeVisible();
  const methodID = await currentPromptId(page);
  expect(methodID).toBeGreaterThan(pinID);

  // A stale answer from the replaced PIN prompt changes nothing.
  await page.evaluate(
    (id) =>
      (window as unknown as { __finglassMock: MockDebug }).__finglassMock.bankingAnswerPin(
        id,
        'stale-pin',
      ),
    pinID,
  );
  await expect(prompt(page).getByRole('heading', { name: 'Choose TAN procedure' })).toBeVisible();
  expect(await currentPromptId(page)).toBe(methodID);

  await answerChoice(page, 'chipTAN optisch');
  await expect(prompt(page).getByRole('heading', { name: 'Choose TAN medium' })).toBeVisible();
  await answerChoice(page, 'Mein Smartphone');

  const tan = prompt(page).getByRole('textbox', { name: 'TAN', exact: true });
  await expect(tan).toBeVisible();
  const image = prompt(page).locator('img.challenge');
  await expect(image).toHaveAttribute('src', /^data:image\/png;base64,/u);
  await answerTan(page, '7F3K-TAN-8812');
  await assertSecretGone(page, '7F3K-TAN-8812');

  await expect(
    prompt(page).getByRole('heading', { name: 'Confirm in your banking app' }),
  ).toBeVisible();
  await answerDecoupled(page);

  await expect(prompt(page)).toHaveCount(0);
  await expect(page.getByRole('status')).toContainText('Synced 2 accounts');
  await expect(sparkasse(page).getByText('Syncing…')).toHaveCount(0);

  // The sync left a redacted trace; the bank card offers to save it.
  const syncTrace = page.getByTestId('sync-trace-2');
  await expect(syncTrace).toBeVisible();
  await syncTrace.getByRole('button', { name: 'Save redacted trace…', exact: true }).click();
  await expect(page.getByText('The redacted trace was saved.')).toBeVisible();

  const consoleText = watcher.consoleText.join('\n');
  expect(consoleText).not.toContain('S3cret-PIN-9931');
  expect(consoleText).not.toContain('7F3K-TAN-8812');
  await assertSecretGone(page, 'S3cret-PIN-9931');
  await assertSecretGone(page, '7F3K-TAN-8812');
  await expectClean(watcher);
  // After the CSP check: the screenshot helper injects a style of its own.
  await shot(page, 'accounts-sync-trace-en-light');
});

test('Sync all keeps one trace per bank and shows one summary line per bank', async ({ page }) => {
  const cases = [
    {
      scenario: 'accounts-sync-all-two-banks-en',
      syncAll: 'Sync all',
      pin: 'Send PIN',
      procedure: 'Use selection',
      tan: 'Confirm TAN',
      save: 'Save redacted trace…',
      confirmed: 'I confirmed it',
    },
    {
      scenario: 'accounts-sync-all-two-banks-de',
      syncAll: 'Alle synchronisieren',
      pin: 'PIN senden',
      procedure: 'Auswahl verwenden',
      tan: 'TAN bestätigen',
      save: 'Verschleierten Verlauf speichern…',
      confirmed: 'Ich habe bestätigt',
    },
  ];
  for (const testCase of cases) {
    await goto(page, testCase.scenario, 1100, 900);
    await page.getByRole('button', { name: testCase.syncAll, exact: true }).click();

    for (let bank = 0; bank < 2; bank += 1) {
      await expect(prompt(page).getByRole('textbox', { name: 'PIN', exact: true })).toBeVisible();
      await answerPin(page, 'S3cret-PIN-9931', testCase.pin);
      await answerChoice(page, 'chipTAN optisch', testCase.procedure);
      await answerChoice(page, 'Mein Smartphone', testCase.procedure);
      await answerTan(page, '7F3K-TAN-8812', testCase.tan);
      await prompt(page).getByRole('button', { name: testCase.confirmed }).click();
    }

    await expect(prompt(page)).toHaveCount(0);
    for (const bankID of [2, 3]) {
      const syncTrace = page.getByTestId(`sync-trace-${bankID}`);
      await expect(syncTrace).toBeVisible();
      await expect(
        syncTrace.getByRole('button', { name: testCase.save, exact: true }),
      ).toBeVisible();
    }

    const banner = page.getByRole('status').filter({ hasText: 'Sparkasse:' });
    await expect(banner).toHaveCount(1);
    await expect(banner).toContainText('Nordlicht Bank:');
    const rendered = await banner.innerText();
    expect(rendered).toContain('\n');
    expect(rendered.split('\n').length).toBeGreaterThanOrEqual(2);
  }
});

test('the connection test walks product id and PIN then saves the trace', async ({ page }) => {
  const watcher = await watch(page);
  await goto(page, 'accounts-no-sync');

  await openTestConnection(page);
  const productIDField = prompt(page).getByRole('textbox', { name: 'Product id', exact: true });
  await expect(productIDField).toHaveAttribute('type', 'password');
  await expect(productIDField).toHaveAttribute('autocomplete', 'off');
  await productIDField.fill('INVENTED-PRODUCT-ID');
  await prompt(page).getByRole('button', { name: 'Continue', exact: true }).click();

  await expect(
    prompt(page).getByRole('heading', { name: 'PIN for Sparkasse', exact: true }),
  ).toBeVisible();
  await assertSecretGone(page, 'INVENTED-PRODUCT-ID');
  await expect(prompt(page).getByText('Remember PIN for syncs')).toHaveCount(0);
  const pinField = prompt(page).getByRole('textbox', { name: 'PIN', exact: true });
  await expect(pinField).toHaveAttribute('type', 'password');
  await pinField.fill('INVENTED-PIN-2468');
  await prompt(page).getByRole('button', { name: 'Send PIN', exact: true }).click();

  await expect(prompt(page)).toHaveCount(0);
  const panel = connectionPanel(page);
  await expect(panel.locator('.verdict-chip')).toHaveText('GO');
  await expect(panel).toContainText('Connection works.');
  await expect(panel.locator('.test-next-step')).toHaveCount(0);
  await expect(panel).toContainText('1 account checked');
  await expect(panel).toContainText('1 account skipped');
  await assertSecretGone(page, 'INVENTED-PIN-2468');

  await panel.getByRole('button', { name: 'Save redacted trace…', exact: true }).click();
  await expect(page.getByText('The redacted trace was saved.')).toBeVisible();
  await expectClean(watcher);
});

test('a refused login shows the NO-GO panel with the bank return code', async ({ page }) => {
  const watcher = await watch(page);
  await goto(page, 'accounts-test-connection-nogo-en-light');

  await runConnectionTest(page);
  const panel = connectionPanel(page);
  await expect(panel.locator('.verdict-chip')).toHaveText('NO-GO');
  await expect(panel).toContainText('The login data is invalid.');
  await expect(panel).toContainText(
    'Check the bank code, user id and PIN in Connection settings, then test again.',
  );
  await expect(panel.locator('.test-codes .code-chip')).toHaveText(['9942']);
  await expect(panel.getByText('Messages from the bank', { exact: true })).toBeVisible();
  const bankMessage = panel.locator('.test-bank-message').filter({ hasText: '9210' });
  await expect(bankMessage).toContainText('HKTAN');
  await expect(bankMessage).toContainText('Invented test message for the mock bank.');
  await expect(
    panel.getByText(
      'Bank messages can contain account details. They are shown only here and are not saved, not even in the trace.',
      { exact: true },
    ),
  ).toBeVisible();
  await expect(panel).not.toContainText('Connection works.');
  await expect(panel.getByRole('button', { name: 'Save redacted trace…' })).toBeVisible();
  await expectClean(watcher);
});

test('cancel at the product id prompt shows the cancelled panel', async ({ page }) => {
  const watcher = await watch(page);
  await goto(page, 'accounts');

  await openTestConnection(page);
  await expect(
    prompt(page).getByRole('heading', { name: 'FinTS product id', exact: true }),
  ).toBeVisible();
  await prompt(page).getByRole('button', { name: 'Cancel', exact: true }).click();
  await expect(prompt(page)).toHaveCount(0);

  const panel = connectionPanel(page);
  await expect(panel.locator('.verdict-chip')).toHaveText('Not completed');
  await expect(panel.locator('.verdict-chip')).toHaveClass(/none/u);
  await expect(panel).toContainText('Connection test cancelled.');
  await expect(panel.getByRole('button', { name: 'Save redacted trace…' })).toHaveCount(0);
  await expectClean(watcher);
});

test('a strong-sync GO leaves the status line without an action', async ({ page }) => {
  const watcher = await watch(page);
  await goto(page, 'accounts-status-strong-sync');

  const status = page.getByTestId('bank-status-2');
  await expect(status).toContainText("Sync can't use this login path yet");
  await expect(status.getByRole('button')).toHaveCount(0);
  await expectClean(watcher);
});

test('a locked bank without a server address points at Connection settings', async ({ page }) => {
  const watcher = await watch(page);
  await goto(page, 'accounts-status-no-server');

  const status = page.getByTestId('bank-status-2');
  await expect(status).toContainText("Add the bank's server address first");
  await status.getByRole('button', { name: 'Connection settings', exact: true }).click();
  await expect(
    page.getByTestId('accounts-dialog').getByRole('heading', {
      name: 'Online banking for Sparkasse',
    }),
  ).toBeVisible();
  await expectClean(watcher);
});

// 800 px is the window's minimum width (cmd/finglass MinWidth).
test('the status line keeps its text and action apart at the narrowest window', async ({
  page,
}) => {
  const cases = [
    [
      'accounts-status-no-server-de',
      'accounts-status-narrow-de',
      'Zuerst die Serveradresse der Bank eintragen',
    ],
    [
      'accounts-status-no-server-fr',
      'accounts-status-narrow-fr',
      "Ajoutez d'abord l'adresse du serveur de la banque",
    ],
  ] as const;
  for (const [scenario, name, want] of cases) {
    await goto(page, scenario, 800, 720);
    const status = page.getByTestId('bank-status-2');
    await expect(status).toContainText(want);
    const boxes = await status.evaluate((element) => {
      const text = element.querySelector('.bank-status-text')?.getBoundingClientRect();
      const action = element.querySelector('.bank-status-action')?.getBoundingClientRect();
      const line = element.getBoundingClientRect();
      return { text, action, line };
    });
    expect(boxes.text).not.toBeNull();
    expect(boxes.action).not.toBeNull();
    const text = boxes.text!;
    const action = boxes.action!;
    const apart = action.left >= text.right - 1 || action.top >= text.bottom - 1;
    expect(apart).toBe(true);
    expect(action.right).toBeLessThanOrEqual(boxes.line.right + 1);
    expect(action.bottom).toBeLessThanOrEqual(boxes.line.bottom + 1);
    await shot(page, name);
  }
});

test('cancel closes the prompt and ends the sync', async ({ page }) => {
  const watcher = await watch(page);
  await goto(page, 'banking-walkthrough');

  await startSync(page);
  await prompt(page).getByRole('textbox', { name: 'PIN', exact: true }).fill('cancel-pin-4711');
  await prompt(page).getByRole('button', { name: 'Cancel', exact: true }).click();
  await expect(prompt(page)).toHaveCount(0);
  await expect(sparkasse(page).getByText('Connecting…')).toHaveCount(0);
  await expect(
    sparkasse(page).getByRole('button', { name: 'Sync now', exact: true }),
  ).toBeVisible();
  await assertSecretGone(page, 'cancel-pin-4711');

  // A fresh sync starts at the PIN prompt again, with an empty field.
  await startSync(page);
  await expect(prompt(page).getByRole('textbox', { name: 'PIN', exact: true })).toHaveValue('');
  await prompt(page).getByRole('button', { name: 'Cancel', exact: true }).click();
  await expect(prompt(page)).toHaveCount(0);
  await expectClean(watcher);
});

test('a TAN cancel clears the field and ends the sync', async ({ page }) => {
  const watcher = await watch(page);
  await goto(page, 'banking-walkthrough');

  await startSync(page);
  await answerPin(page, 'pin-2468');
  await answerChoice(page, 'chipTAN optisch');
  await answerChoice(page, 'Mein Smartphone');

  const tan = prompt(page).getByRole('textbox', { name: 'TAN', exact: true });
  await expect(tan).toHaveAttribute('type', 'password');
  await tan.fill('cancel-tan-1357');
  await prompt(page).getByRole('button', { name: 'Cancel', exact: true }).click();
  await expect(prompt(page)).toHaveCount(0);
  await expect(sparkasse(page).getByText('Connecting…')).toHaveCount(0);
  await assertSecretGone(page, 'cancel-tan-1357');
  await expectClean(watcher);
});

test('Sync all shows its progress and can be cancelled', async ({ page }) => {
  const watcher = await watch(page);
  await goto(page, 'banking-walkthrough');

  await page.getByRole('button', { name: 'Sync all', exact: true }).click();
  await expect(page.getByText('1/1 · Sparkasse')).toBeVisible();
  await expect(prompt(page).getByRole('heading', { name: 'PIN for Sparkasse' })).toBeVisible();
  await prompt(page).getByRole('button', { name: 'Cancel', exact: true }).click();
  await expect(prompt(page)).toHaveCount(0);
  await expect(page.getByText('1/1 · Sparkasse')).toHaveCount(0);
  await expect(page.getByRole('button', { name: 'Sync all', exact: true })).toBeVisible();
  await expectClean(watcher);
});

test('Remember PIN is only offered when the prompt allows it', async ({ page }) => {
  await goto(page, 'accounts-pin');
  await expect(prompt(page).getByText('Remember PIN for syncs')).toHaveCount(0);
  await expect(prompt(page).getByRole('textbox', { name: 'PIN', exact: true })).toHaveAttribute(
    'type',
    'password',
  );

  await goto(page, 'accounts-pin-remember');
  await expect(prompt(page).getByText('Remember PIN for syncs')).toBeVisible();
  await expect(
    prompt(page).getByText("Kept in your system's secure credential store"),
  ).toBeVisible();

  // The box is only one with the prompt, and cancelling clears it for the next.
  await prompt(page).getByRole('checkbox', { name: 'Remember PIN for syncs' }).check();
  await prompt(page).getByRole('button', { name: 'Cancel', exact: true }).click();
  await expect(prompt(page)).toHaveCount(0);
});

test('the add-online-bank dialog searches and stores a login', async ({ page }) => {
  const watcher = await watch(page);
  await goto(page, 'banking-walkthrough');

  await page.getByRole('button', { name: 'Add bank', exact: true }).click();
  const dialog = page.getByTestId('accounts-dialog');
  await expect(dialog.getByRole('heading', { name: 'Add bank' })).toBeVisible();
  await page.getByRole('radio', { name: 'Online banking (FinTS)' }).click();

  await dialog.getByLabel('Search bank: name, BLZ, BIC or IBAN').fill('hypo');
  await dialog.getByRole('button', { name: /Rheintal Hypobank/u }).click();
  await expect(dialog.getByLabel('Bank name')).toHaveValue('Rheintal Hypobank');
  await expect(dialog.getByLabel('BLZ (8 digits)')).toHaveValue('70020270');
  await expect(dialog.getByLabel('BIC (optional)')).toHaveValue('HYVEDEMM488');

  await dialog.getByLabel('User ID (Anmeldename / Legitimations-ID)').fill('invented-user');
  await dialog.getByLabel('FinTS server URL').fill('https://fints.example/pintan');
  await dialog.getByRole('button', { name: 'Add', exact: true }).click();

  await expect(dialog).toHaveCount(0);
  await expect(page.getByRole('status')).toContainText('Added Rheintal Hypobank');
  const card = page.getByTestId('bank-card-3');
  await expect(card).toContainText('Rheintal Hypobank');
  await expect(card.getByText('BLZ 70020270 · BIC HYVEDEMM488')).toBeVisible();

  await card.locator('.bank-head').getByRole('button', { name: 'More' }).click();
  await expect(card.getByRole('menu')).toBeVisible();
  await expect(card.getByRole('menuitemcheckbox', { name: 'Include in Sync all' })).toBeVisible();
  await expectClean(watcher);
});

test('the add-online-bank dialog maps a typed branch BLZ and keeps filled fields', async ({
  page,
}) => {
  const watcher = await watch(page);
  await goto(page, 'banking-walkthrough');

  await page.getByRole('button', { name: 'Add bank', exact: true }).click();
  const dialog = page.getByTestId('accounts-dialog');
  await page.getByRole('radio', { name: 'Online banking (FinTS)' }).click();

  await dialog.getByLabel('BLZ (8 digits)').fill('10020890');
  await expect(dialog.getByLabel('Bank name')).toHaveValue('Rheintal Hypobank');
  await expect(dialog.getByLabel('BLZ (8 digits)')).toHaveValue('70020270');
  await expect(dialog.getByLabel('BIC (optional)')).toHaveValue('HYVEDEMM488');
  await expect(
    dialog.getByText("This bank's online banking uses bank code 70020270"),
  ).toBeVisible();

  await dialog.getByLabel('Bank name').fill('My bank');
  await dialog.getByLabel('BIC (optional)').fill('MYBIC');
  await dialog.getByLabel('BLZ (8 digits)').fill('10020890');
  await expect(dialog.getByLabel('Bank name')).toHaveValue('My bank');
  await expect(dialog.getByLabel('BIC (optional)')).toHaveValue('MYBIC');

  await dialog.getByLabel('BLZ (8 digits)').fill('1002');
  await expect(dialog.getByLabel('BLZ (8 digits)')).toHaveValue('1002');
  await expect(dialog.getByLabel('Bank name')).toHaveValue('My bank');
  await expect(dialog.getByLabel('BIC (optional)')).toHaveValue('MYBIC');
  await expect(dialog.getByText("This bank's online banking uses bank code")).toHaveCount(0);

  await expectClean(watcher);
});

test('a BLZ error is shown below the BLZ field, not the bank name', async ({ page }) => {
  await goto(page, 'accounts-add-online-bank');
  await page.getByRole('radio', { name: 'Online banking (FinTS)' }).click();

  const dialog = page.getByTestId('accounts-dialog');
  const blz = dialog.getByLabel('BLZ (8 digits)');
  await expect(blz).toHaveAttribute('aria-invalid', 'true');

  const blzField = blz.locator('xpath=ancestor::div[contains(@class, "outlined-field")]');
  await expect(blzField.getByText('BLZ must be 8 digits')).toBeVisible();

  const nameField = dialog
    .getByLabel('Bank name')
    .locator('xpath=ancestor::div[contains(@class, "outlined-field")]');
  await expect(nameField.getByText('BLZ must be 8 digits')).toHaveCount(0);
});

test('an online-only field error stays hidden while Offline is selected', async ({ page }) => {
  await goto(page, 'accounts-add-online-bank');
  const dialog = page.getByTestId('accounts-dialog');

  // The scenario carries a BLZ error, but Offline has no BLZ field.
  await expect(dialog.getByRole('alert')).toHaveCount(0);
  await expect(dialog.getByText('BLZ must be 8 digits')).toHaveCount(0);

  await page.getByRole('radio', { name: 'Online banking (FinTS)' }).click();
  const blz = dialog.getByLabel('BLZ (8 digits)');
  await expect(blz).toHaveAttribute('aria-invalid', 'true');
  const alerts = dialog.getByRole('alert');
  await expect(alerts).toHaveCount(1);
  await expect(alerts).toHaveText('BLZ must be 8 digits');
});

test('the add-online-bank dialog fills an empty server address and keeps a typed one', async ({
  page,
}) => {
  await goto(page, 'banking-walkthrough');
  await page.getByRole('button', { name: 'Add bank', exact: true }).click();
  const dialog = page.getByTestId('accounts-dialog');
  await page.getByRole('radio', { name: 'Online banking (FinTS)' }).click();

  const server = dialog.getByLabel('FinTS server URL');
  await dialog.getByLabel('BLZ (8 digits)').fill('10020890');
  await expect(server).toHaveValue('https://fints.example.test/rheintal');

  await server.fill('https://typed.example.test/bank');
  await dialog.getByLabel('BLZ (8 digits)').fill('20050550');
  await expect(server).toHaveValue('https://typed.example.test/bank');
});

test('every banking scenario renders without a CSP or console error', async ({ page }) => {
  const watcher = await watch(page);

  const scenarios = [
    'accounts-add-online-bank',
    'accounts-add-online-bank-search',
    'accounts-add-online-bank-central-note',
    'accounts-add-online-bank-no-match-de-dark',
    'accounts-bank-menu-en-light',
    'accounts-bank-menu-de-dark',
    'accounts-connection',
    'accounts-history',
    'accounts-sync-all',
    'accounts-sync-per-bank',
    'accounts-status-strong-sync',
    'accounts-status-no-server',
    'accounts-status-no-server-de',
    'accounts-status-no-server-fr',
    'accounts-syncing',
    'accounts-pin',
    'accounts-pin-remember',
    'accounts-tan-method',
    'accounts-tan-medium',
    'accounts-tan-photo',
    'accounts-tan-text',
    'accounts-decoupled',
    'accounts-test-connection-en-dark',
    'accounts-test-connection-nogo-en-light',
    'accounts-test-connection-nogo-en-dark',
    'accounts-test-saved-pin',
    'accounts-test-saved-pin-rejected-de',
    'banking-walkthrough',
  ];
  for (const scenario of scenarios) {
    await goto(page, scenario);
    await expect(page.locator('#app > *').first()).toBeVisible();
  }

  // Every dialog closes with Escape again.
  await goto(page, 'accounts-connection');
  await page.keyboard.press('Escape');
  await expect(page.getByTestId('accounts-dialog')).toHaveCount(0);

  await goto(page, 'accounts-history');
  await page.keyboard.press('Escape');
  await expect(page.getByTestId('accounts-dialog')).toHaveCount(0);

  await goto(page, 'accounts-pin');
  await page.keyboard.press('Escape');
  await expect(prompt(page)).toHaveCount(0);

  await expectClean(watcher);
});
