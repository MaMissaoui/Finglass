import { expect, test, type Page } from '@playwright/test';

// Every dialog and input screen puts focus where typing starts: the shared
// dialogFocus action (or UnlockView's own focus call for the unlock screen).

type Watcher = {
  problems: string[];
  csp: () => Promise<string[]>;
};

async function watch(page: Page): Promise<Watcher> {
  const problems: string[] = [];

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
    if (message.type() !== 'error') {
      return;
    }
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
  const query = scenario === '' ? '' : `?scenario=${scenario}`;
  await page.goto(`/${query}`);
  await expect(page.locator('#app > *').first()).toBeVisible();
  await page.evaluate(async () => {
    await document.fonts.ready;
  });
}

async function expectClean(watcher: Watcher): Promise<void> {
  expect(await watcher.csp()).toEqual([]);
  expect(watcher.problems).toEqual([]);
}

function listRows(page: Page) {
  return page.getByTestId('transactions-list').locator('.row:not(.pending)');
}

test('the PIN prompt focuses its field and typing then Enter submits', async ({ page }) => {
  const watcher = await watch(page);
  await goto(page, 'accounts-pin');
  const prompt = page.getByTestId('banking-prompt');
  const pinField = prompt.getByRole('textbox', { name: 'PIN', exact: true });
  await expect(pinField).toBeFocused();
  await page.keyboard.type('INVENTED-PIN-2468');
  await page.keyboard.press('Enter');
  await expect(prompt).toHaveCount(0);
  await expectClean(watcher);
});

test('the TAN prompt focuses its field', async ({ page }) => {
  const watcher = await watch(page);
  await goto(page, 'accounts-tan-text');
  const tanField = page
    .getByTestId('banking-prompt')
    .getByRole('textbox', { name: 'TAN', exact: true });
  await expect(tanField).toBeFocused();
  await expectClean(watcher);
});

test('the TAN method prompt focuses its first radio so arrows work at once', async ({ page }) => {
  const watcher = await watch(page);
  await goto(page, 'accounts-tan-method');
  const prompt = page.getByTestId('banking-prompt');
  const radios = prompt.getByRole('radio');
  await expect(radios).toHaveCount(2);
  // None of the radios is preselected, so the first one is the focus target.
  await expect(radios.nth(0)).toBeFocused();
  await page.keyboard.press('ArrowDown');
  await expect(radios.nth(0)).toHaveAttribute('aria-checked', 'false');
  await expect(radios.nth(1)).toHaveAttribute('aria-checked', 'true');
  await expect(radios.nth(1)).toBeFocused();
  await expectClean(watcher);
});

test('the connection test focuses the product id field', async ({ page }) => {
  const watcher = await watch(page);
  await goto(page, 'accounts-no-sync');
  const bank = page.getByTestId('bank-card-2');
  await bank.locator('.bank-head').getByRole('button', { name: 'More', exact: true }).click();
  await bank.getByRole('menuitem', { name: 'Test connection', exact: true }).click();
  const field = page
    .getByTestId('banking-prompt')
    .getByRole('textbox', { name: 'Product id', exact: true });
  await expect(field).toBeFocused();
  await expectClean(watcher);
});

test('the decoupled prompt without a field focuses its container', async ({ page }) => {
  const watcher = await watch(page);
  await goto(page, 'accounts-decoupled');
  const prompt = page.getByTestId('banking-prompt');
  await expect(prompt.getByRole('heading', { name: 'Confirm in your banking app' })).toBeVisible();
  await expect(prompt).toBeFocused();
  await expect(
    prompt.getByRole('button', { name: 'I confirmed it', exact: true }),
  ).not.toBeFocused();
  await expectClean(watcher);
});

test('the FinDesk import passphrase dialog focuses its field', async ({ page }) => {
  const watcher = await watch(page);
  await goto(page, 'settings-findesk-passphrase-en');
  const field = page
    .getByTestId('findesk-passphrase-dialog')
    .getByRole('textbox', { name: 'Passphrase', exact: true });
  await expect(field).toBeFocused();
  await expectClean(watcher);
});

test('the backup passphrase dialog focuses its field', async ({ page }) => {
  const watcher = await watch(page);
  await goto(page, 'settings-restore-passphrase-en');
  const field = page
    .getByTestId('restore-passphrase-dialog')
    .getByRole('textbox', { name: 'Passphrase', exact: true });
  await expect(field).toBeFocused();
  await expectClean(watcher);
});

test('the add transaction dialog focuses its first field', async ({ page }) => {
  const watcher = await watch(page);
  await goto(page, 'transactions-add-en');
  const field = page.getByTestId('add-transaction-dialog').getByLabel('Date (dd.mm.yyyy)');
  await expect(field).toBeFocused();
  await expectClean(watcher);
});

test('a delete confirmation focuses the dialog container, never its delete button', async ({
  page,
}) => {
  const watcher = await watch(page);
  await goto(page, 'transactions-en-light', 1440, 720);

  const first = listRows(page).first();
  await first.getByRole('button', { name: 'More' }).click();
  await page.getByRole('button', { name: 'Delete', exact: true }).click();
  const dialog = page.getByTestId('delete-transaction-dialog');
  await expect(dialog.getByRole('heading', { name: 'Delete transaction?' })).toBeVisible();

  const container = dialog.locator('.modal');
  await expect(container).toBeFocused();
  await expect(dialog.getByRole('button', { name: 'Delete', exact: true })).not.toBeFocused();

  // Enter from the container focus must not confirm the destructive action.
  await page.keyboard.press('Enter');
  await expect(dialog).toBeVisible();

  await dialog.getByRole('button', { name: 'Cancel', exact: true }).click();
  await expect(dialog).toHaveCount(0);
  await expectClean(watcher);
});

test('cancelling a dialog restores focus to the button that opened it', async ({ page }) => {
  const watcher = await watch(page);
  await goto(page, 'transactions-en-light', 1440, 720);

  const addButton = page.getByRole('button', { name: 'Add', exact: true });
  await addButton.click();
  const dialog = page.getByTestId('add-transaction-dialog');
  await expect(dialog.getByLabel('Date (dd.mm.yyyy)')).toBeFocused();
  await dialog.getByRole('button', { name: 'Cancel', exact: true }).click();
  await expect(dialog).toHaveCount(0);
  await expect(addButton).toBeFocused();
  await expectClean(watcher);
});

test('the migration wizard focuses the first field of the step it shows', async ({ page }) => {
  const watcher = await watch(page);
  await goto(page, 'migration-welcome', 560, 700);

  // The welcome step has no field: its container takes focus.
  await expect(page.locator('.step')).toBeFocused();
  await page.getByRole('button', { name: 'Migrate from FinDesk', exact: true }).click();

  // The profile step opens with its first field, the FinDesk passphrase.
  const passphrase = page.getByRole('textbox', { name: 'FinDesk passphrase', exact: true });
  await expect(passphrase).toBeFocused();

  // The summary step has no field either: its container takes focus.
  await goto(page, 'migration-summary', 560, 700);
  await expect(page.locator('.step')).toBeFocused();
  await expectClean(watcher);
});

test('the unlock view focuses its passphrase field on load', async ({ page }) => {
  const watcher = await watch(page);
  await goto(page, 'restored', 560, 700);
  await expect(page.getByRole('textbox', { name: 'Passphrase', exact: true })).toBeFocused();
  await expectClean(watcher);
});
