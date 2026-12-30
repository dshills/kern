import { test, expect } from "@playwright/test";

for (const width of [1440, 1024, 768, 390]) {
  test("Home at " + width, async ({ page }, info) => {
    await page.setViewportSize({ width, height: width > 1050 ? 940 : 850 });
    const errors = [];
    page.on("pageerror", (e) => errors.push(e.message));
    await page.goto("/");
    await page.evaluate(() => document.fonts.ready);
    await expect(page.locator("#film")).not.toHaveAttribute("src", /.+/);
    await page.screenshot({ path: info.outputPath("home.png") });
    expect(
      await page.evaluate(() => document.body.scrollWidth),
    ).toBeLessThanOrEqual(width);
    if (width < 891) await page.getByLabel("Toggle navigation").click();
    await page.getByRole("link", { name: "Benchmarks", exact: true }).click();
    for (const name of ["Compile times", "Throughput", "Edit speed"]) {
      await page.getByRole("button", { name, exact: true }).click();
      const chart = page.locator(".charts a:visible img");
      await expect(chart).toHaveJSProperty("complete", true);
      expect(await chart.evaluate((img) => img.naturalWidth)).toBeGreaterThan(
        0,
      );
    }
    await page.locator(".hero").scrollIntoViewIfNeeded();
    await page.getByLabel("Play animation").click();
    await expect
      .poll(() => page.locator("#film").evaluate((video) => video.currentTime))
      .toBeGreaterThan(0.2);
    await page.getByLabel("Pause animation").click();
    expect(errors).toEqual([]);
  });
}
test("Compiler diagnoses real edits and recovers", async ({ page }, info) => {
  page.on("pageerror", console.error);
  page.on("console", (m) => {
    if (m.type() === "error") console.error(m.text());
  });
  await page.goto("/#playground");
  const check = page.getByRole("button", { name: "Check code" });
  const feedback = page.getByRole("status");
  await check.click();
  await expect(feedback).toContainText("Check passed");
  await page
    .locator("#playground")
    .screenshot({ path: info.outputPath("editor.png") });
  await page.getByRole("button", { name: /Change a value/ }).click();
  await check.click();
  await expect(feedback).toContainText("Check passed");
  const code = page.locator("#source");
  await code.fill((await code.inputValue()).replace("edit", "view"));
  await check.click();
  await expect(feedback).toContainText("Line 4");
  await page.getByRole("button", { name: /Fix a type error/ }).click();
  await check.click();
  await expect(feedback).toContainText("Line 4");
  await code.fill((await code.inputValue()).replace("42u64", "42i32"));
  await check.click();
  await expect(feedback).toContainText("Check passed");
  await page.getByLabel("Reset example").click();
  await expect(code).toHaveValue(/42u64/);
});
test("Getting started", async ({ page }, info) => {
  await page.goto("/");
  await page.locator(".pitch").getByText("Get started").click();
  await expect(page.getByRole("heading", { level: 1 })).toContainText(
    "Your first Kern project",
  );
  await page.screenshot({ path: info.outputPath("docs.png") });
  await page.getByRole("link", { name: "Coding with AI", exact: true }).click();
  await expect(page).toHaveURL(/docs\/ai-coding\//);
});
test("All guides fit a phone and resolve their local links", async ({
  page,
}) => {
  await page.setViewportSize({ width: 375, height: 830 });
  await page.goto("/docs/");
  const guides = await page
    .locator("aside nav a")
    .evaluateAll((links) => links.map((a) => a.href));
  expect(guides.length).toBeGreaterThan(5);
  const pages = new Map(),
    anchors = [];
  for (const url of guides) {
    await page.goto(url);
    expect(
      await page.evaluate(() => document.body.scrollWidth),
      url,
    ).toBeLessThanOrEqual(375);
    pages.set(
      url,
      await page.locator("[id]").evaluateAll((nodes) => nodes.map((n) => n.id)),
    );
    anchors.push(
      ...(await page
        .locator("article a")
        .evaluateAll((nodes) => nodes.map((n) => n.href))),
    );
  }
  for (const href of anchors) {
    if (!href.startsWith(new URL(page.url()).origin + "/docs/")) continue;
    const [url, hash] = href.split("#");
    expect(pages.has(url), url).toBeTruthy();
    if (hash) expect(pages.get(url)).toContain(hash);
  }
});

test("Homepage animation and both interactive demos load", async ({
  page,
}, info) => {
  await page.emulateMedia({ reducedMotion: "no-preference" });
  await page.setViewportSize({ width: 1360, height: 870 });
  await page.goto("/");
  await expect
    .poll(() => page.locator("#film").evaluate((video) => video.currentTime))
    .toBeGreaterThan(0.6);
  await page.screenshot({ path: info.outputPath("movie.png") });
  await page.emulateMedia({ reducedMotion: "reduce" });
  await expect(page.locator("#film")).toHaveJSProperty("paused", true);
  for (const path of ["/nightline.html", "/knot.html"]) {
    await page.goto(path);
    await expect(page.locator("#status")).toContainText(/webgpu|webgl/i);
    await expect(page.locator("canvas")).toBeVisible();
    await page.locator("#play").click();
    await expect(page.locator("#play")).toHaveText("Pause");
  }
});
