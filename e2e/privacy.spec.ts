import { expect, test } from '@playwright/test';

test.describe('Privacy Policy Page', () => {
  test('renders updated date, meta description, and verified data disclosures', async ({ page }) => {
    await page.goto('/privacy');

    await expect(page).toHaveTitle(/Privacy Policy — Travel App/);

    const metaDescription = await page
      .locator('meta[name="description"]')
      .getAttribute('content');
    expect(metaDescription).toBeTruthy();
    expect(metaDescription).toContain('FlightClaw');
    expect(metaDescription).toContain('Axiom');

    const card = page.locator('.privacy-card');
    await expect(card).toBeVisible();
    await expect(card.locator('.updated')).toContainText('December 23, 2026');

    const bodyText = await card.innerText();
    for (const term of [
      'stored PDFs',
      'Gemini',
      'OpenAI',
      'Ollama',
      'FlightClaw',
      'Axiom',
      'loyalty member numbers',
      'payment card products',
      'abandoned previews',
    ]) {
      expect(bodyText.toLowerCase()).toContain(term.toLowerCase());
    }
  });
});
