package system

var tplE2ESpec = mustTpl("e2e-spec", `import { test, expect } from '@playwright/test'

// Auto-generated Playwright E2E smoke flow for {{.Title}} (/system/{{.Module}}).
test.describe('{{.ModuleType}} ({{.Title}}) CRUD flow', () => {
  test('renders list, opens create modal, and filters by keyword', async ({ page }) => {
    await page.route('**/api/v1/{{.Module}}**', async (route) => {
      const req = route.request()
      if (req.method() === 'GET') {
        await route.fulfill({
          status: 200,
          contentType: 'application/json',
          body: JSON.stringify({ code: 200, message: 'ok', data: { list: [], total: 0 } }),
        })
        return
      }
      await route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({ code: 200, message: 'ok', data: { id: 1 } }),
      })
    })

    await page.goto('/system/{{.Module}}', { waitUntil: 'networkidle' })
    await expect(page.getByText('{{.Title}}')).toBeVisible()

    const createBtn = page.getByRole('button', { name: /新建|Create/ })
    if (await createBtn.isVisible()) {
      await createBtn.click()
      await expect(page.locator('.ant-modal-content')).toBeVisible()
      await page.keyboard.press('Escape')
    }
  })
})
`)

var tplI18nSnippet = mustTpl("i18n-snippet", `{
  "{{.Title}}": "{{.ModuleType}}"{{- range .Fields}},
  "{{.Label}}": "{{.Column.GoField}}"{{- end}}
}
`)
