'use strict';

// Different working hours on different days. Settings › Working hours is one form without a mode: the owner's
// two sets of hours are entered from the default ones and saved, the status and Prompts say them, days are
// dragged from one line to the other, a text that is no time stays unsaved, and a line is removed again. The
// same at 1440 px and at 390 px, with a picture of every state. Nothing here depends on the hour or the
// weekday in which it runs: it never asks whether the hours are open, when they close or which date comes next.

const assert = require('node:assert/strict');
const {launch} = require('./e2e-browser.cjs');
const {
  button,
  desktop,
  heading,
  helpers,
  hours,
  phone,
  role,
  settled,
  watch,
} = require('./e2e-chain-support.cjs');
const {atRest, until} = require('./e2e-locator.cjs');
const {printPageState} = require('./e2e-page-diagnostics.cjs');
const {withService} = require('./e2e-schedule-support.cjs');
const {capture} = require('./e2e-screenshot-support.cjs');
const {limit} = require('./e2e-time.cjs');

const port = Number(process.env.NIGHTAGENT_E2E_HOURS_PORT || 18430);
const weekdays = ['Sunday', 'Monday', 'Tuesday', 'Wednesday', 'Thursday', 'Friday', 'Saturday'];
const sunToThu = weekdays.slice(0, 5);
const friSat = weekdays.slice(5);
// The hours the service starts with. Its chain and its inbox are empty, so no run starts in them.
const simple = {days: sunToThu, start: '17:00', stop_after: '07:30', timezone: 'UTC'};
// The two sets of hours that are entered: as the service stores them, and as the pages say them.
const rows = ['Sun-Thu 18:30-07:30', 'Fri-Sat 00:00-23:00'];
const words = ['Sun–Thu 18:30–07:30', 'Fri–Sat 00:00–23:00'];
const first = {days: sunToThu, start: '18:30', stop: '07:30'};
const second = {days: friSat, start: '00:00', stop: '23:00'};

const field = (scope, name) => scope.getByLabel(name, {exact: true});
const form = (page) => page.locator('[data-key="schedule.windows"]');
const line = (page, number) => page.locator(`[data-row="${number - 1}"]`);
const addLine = (page) => button(page, 'Other days, other hours');
const unsaved = (page) => role(page, 'region', 'Unsaved changes');

// says waits until the element holds the text, and then checks that it holds nothing else.
async function says(locator, text) {
  await locator.filter({hasText: text}).waitFor();
  assert.equal((await locator.innerText()).trim(), text);
}

// The names of the lines, which are their hours in words.
const linesOf = (page) =>
  page
    .locator('[data-row]')
    .evaluateAll((lines) => lines.map((item) => item.getAttribute('aria-label')));

// A time is written and the field is left, which is when it settles.
async function write(scope, name, text) {
  await field(scope, name).fill(text);
  await field(scope, name).blur();
}

// The hours that a line shows.
async function hoursOfLine(page, number) {
  const scope = line(page, number);
  await scope.waitFor();
  const states = await Promise.all(
    weekdays.map((name) => button(scope, name).getAttribute('aria-pressed')),
  );
  return {
    days: weekdays.filter((_, index) => states[index] === 'true'),
    start: await field(scope, 'Start').inputValue(),
    stop: await field(scope, 'End').inputValue(),
  };
}

// The pointer is pressed on one day of a line, dragged over the days up to another, and let go.
async function drag(page, number, from, to) {
  // On a phone the form begins below the sections, and the mouse works where the page shows.
  await line(page, number).scrollIntoViewIfNeeded();
  const centre = async (name) => {
    const box = await button(line(page, number), name).boundingBox();
    return [box.x + box.width / 2, box.y + box.height / 2];
  };
  await page.mouse.move(...(await centre(from)));
  await page.mouse.down();
  await page.mouse.move(...(await centre(to)), {steps: 6});
  await page.mouse.up();
}

// shot takes the picture of a state once the page stands still, and checks that neither the page nor a
// dialog on it scrolls sideways.
async function shot(page, name) {
  await settled(page);
  const widths = await page.evaluate(() =>
    [document.documentElement, ...document.querySelectorAll('[aria-modal=true]')].map((element) => [
      element.scrollWidth,
      element.clientWidth,
    ]),
  );
  for (const [width, available] of widths)
    assert.ok(width <= available, `${name} scrolls sideways: ${width} px in ${available} px`);
  await capture(page, name);
}

// What a finger presses in every line: the days, the border around both times and ×; then the add line and the
// time zone. A day is as wide as a seventh of the line allows, so its height is what is measured.
const controls = (page, count) => [
  ...Array.from({length: count}, (_, index) => index + 1).flatMap((number) => [
    ...weekdays.map((name) => [`${name} of line ${number}`, button(line(page, number), name)]),
    [`the times of line ${number}`, field(line(page, number), 'Start').locator('xpath=..')],
    ...(count > 1
      ? [[`× of line ${number}`, line(page, number).getByRole('button', {name: /^Remove /})]]
      : []),
  ]),
  ['the add line', addLine(page)],
  ['Time zone', page.locator('summary[aria-label="Time zone"]')],
];

// On a phone every control of the form is as high as a finger needs.
async function fingerHigh(name, controls) {
  // The page is laid out anew after a row was added: a control counts once two looks agree.
  const heights = await atRest(
    name + ' controls',
    () =>
      Promise.all(
        controls.map(async ([, control]) => {
          const box = await control.boundingBox();
          return box && Math.round(box.height);
        }),
      ),
    limit(5000),
  );
  assert.deepEqual(
    controls.map(([label], index) => [label, heights[index]]).filter(([, height]) => height < 44),
    [],
    name + ' has controls under 44 px',
  );
}

// Beside the menu and the sections the form is narrow long before the window is: no part of a line may leave
// it, and the words about its length may not fall apart into a column. The × may reach 10 px into the margin:
// its touch area is larger than its picture.
async function fitsBetween(page, size) {
  for (const width of [1100, 900, 768, 640, 480]) {
    await page.setViewportSize({...size, width});
    await settled(page);
    const wrong = await form(page).evaluate((element) => {
      const outer = element.getBoundingClientRect();
      return [...element.querySelectorAll('[data-row] button, [data-row] input, [data-length]')]
        .map((part) => [part, part.getBoundingClientRect()])
        .filter(
          ([part, box]) =>
            box.right > outer.right + 12 ||
            ('length' in part.dataset && (box.height > 40 || box.width < 20)),
        )
        .map(
          ([part, box]) => `${part.ariaLabel || part.innerText} at ${box.right} of ${outer.right}`,
        );
    });
    assert.deepEqual(wrong, [], `a line of hours does not fit at ${width} px`);
  }
  await page.setViewportSize(size);
}

async function exercise(service, size) {
  const page = await service.context.newPage();
  const {goto, request} = helpers(service, page);
  const name = (state) => `hours-${state}-${size.width}`;
  const openSettings = async () => {
    await goto('settings');
    const tab = role(page, 'tab', 'Working hours');
    await tab.waitFor();
    assert.equal(
      await tab.getAttribute('aria-selected'),
      'true',
      'Settings did not open on Working hours',
    );
    // Under 620 px plain #settings is the list of sections alone, and the section is one press away. The
    // press also keeps the section in view when a wide window is made narrow.
    await tab.click();
    await form(page).waitFor();
  };
  // An edit takes the last "Settings saved." away, so the sentence that is waited for is of this save.
  const save = async () => {
    await button(unsaved(page), 'Save').click();
    await page.getByText('Settings saved.', {exact: true}).waitFor();
  };
  // The status is asked until it has the hours of the save before it, so a service that is late with them
  // fails by name. inForce are the rows of hours.windows.
  const statusWith = (label, inForce) =>
    until(
      `the status to have ${label} as the hours in force`,
      async () => {
        const status = await request('/status');
        return JSON.stringify(status.hours.windows) === JSON.stringify(inForce) && status;
      },
      limit(5000),
    );
  // The lines are asked until they say the hours, so a form that is late with them fails by name.
  const lines = (expected) =>
    until(
      `the lines to be ${expected.join(', ')}`,
      async () => JSON.stringify(await linesOf(page)) === JSON.stringify(expected),
      limit(5000),
    );

  try {
    await page.setViewportSize(size);

    // 1. The default hours are one line, and nothing asks for a mode.
    await openSettings();
    await lines(['Sun–Thu 17:00–07:30']);
    assert.deepEqual(await hoursOfLine(page, 1), {days: sunToThu, start: '17:00', stop: '07:30'});
    for (const gone of ['Simple', 'Advanced', 'Add hours', 'Every day'])
      assert.equal(await button(page, gone).count(), 0, gone + ' is still there');
    if (size === phone) await fingerHigh(name('simple'), controls(page, 1));
    await shot(page, name('simple'));

    // 2. The owner's hours: a new start, then a line for the days that are left, with its own times.
    await write(line(page, 1), 'Start', '1830');
    await addLine(page).click();
    assert.deepEqual(await hoursOfLine(page, 2), {days: friSat, start: '18:30', stop: '07:30'});
    await write(line(page, 2), 'Start', '0');
    await write(line(page, 2), 'End', '23');
    await lines(words);
    assert.deepEqual(await hoursOfLine(page, 2), second);
    // The strip of the week says in words that Thursday's hours run on into Friday's.
    await page.getByRole('img', {name: /Thu 18:30 to Fri 23:00/}).waitFor();
    if (size === phone) await fingerHigh(name('advanced'), controls(page, 2));
    await shot(page, name('advanced'));
    if (size !== phone) await fitsBetween(page, size);

    // 3. Both are saved, and a page that is loaded anew shows them.
    await save();
    await page.reload();
    await form(page).waitFor();
    await lines(words);
    assert.deepEqual(await hoursOfLine(page, 1), first);
    assert.deepEqual(await hoursOfLine(page, 2), second);
    await shot(page, name('saved'));

    // 4. The status has the rows in force and the rows of the setting.
    const withRows = await statusWith('both rows', rows);
    assert.deepEqual(withRows.schedule.windows, rows);
    assert.equal(typeof withRows.hours.open, 'boolean');
    assert.equal(typeof withRows.hours.opens, 'string');
    assert.ok(
      !Number.isNaN(Date.parse(withRows.hours.opens)),
      'hours.opens is no time: ' + withRows.hours.opens,
    );

    // 5. Prompts ends its line about the working hours with them.
    await goto('prompts');
    await heading(page, 'The queue is empty').waitFor();
    await says(hours(page).locator('[data-week-words]'), words.join(', ') + '.');
    await shot(page, name('prompts'));

    // 6. A day belongs to one line. Dragging over Friday and Saturday in the first line takes them from the
    // second, which then asks for its days; dragging over them there gives them back.
    await openSettings();
    await lines(words);
    await drag(page, 1, 'Friday', 'Saturday');
    await lines(['Every day 18:30–07:30', 'Hours without a day']);
    await line(page, 2).getByText('Pick its days', {exact: true}).waitFor();
    assert.equal(await addLine(page).count(), 0, 'a line can be added while one has no day');
    await shot(page, name('dragged'));
    await drag(page, 2, 'Saturday', 'Friday');
    await lines(words);
    await unsaved(page).waitFor({state: 'detached'});

    // 7. A text that is no time stays in its field and says so. The time that was there is not saved for it.
    await write(line(page, 2), 'End', '25:00');
    await says(line(page, 2).getByRole('alert'), '“25:00” is not a time. Write it like 18:30.');
    assert.equal(await field(line(page, 2), 'End').inputValue(), '25:00');
    await shot(page, name('wrong-time'));
    await write(line(page, 2), 'End', '6:30 pm');
    await lines([words[0], 'Fri–Sat 00:00–18:30']);
    await write(line(page, 2), 'End', '23.00');
    await lines(words);
    await unsaved(page).waitFor({state: 'detached'});

    // 8. × takes a line away. The one that is left is saved as the three settings, without rows.
    await line(page, 2)
      .getByRole('button', {name: 'Remove ' + words[1], exact: true})
      .click();
    await lines([words[0]]);
    assert.equal(await page.getByRole('button', {name: /^Remove /}).count(), 0);
    await save();
    const withoutRows = await statusWith('the first row alone', [rows[0]]);
    assert.deepEqual(withoutRows.schedule.windows, []);
    assert.equal(withoutRows.schedule.start, first.start);
    await shot(page, name('simple-again'));

    // The next width starts from the hours of the service again.
    await write(line(page, 1), 'Start', simple.start);
    await save();
    const {schedule} = await statusWith('the hours it started with', ['Sun-Thu 17:00-07:30']);
    assert.equal(schedule.start, simple.start);
    assert.deepEqual(schedule.windows, []);
    await page.close();
  } catch (error) {
    await printPageState(page);
    throw error;
  }
}

async function main() {
  const browser = await launch();
  try {
    const options = {basePath: '', port, schedule: simple, viewport: desktop};
    await withService(browser, options, async (service) => {
      const verify = watch(service.context, service.host);
      for (const size of [desktop, phone]) await exercise(service, size);
      verify();
    });
    console.log(
      'Two sets of working hours were entered, saved, said on Prompts, dragged and reduced to one line at desktop and phone widths.',
    );
  } finally {
    await browser.close();
  }
}

main().catch((error) => {
  console.error(error);
  process.exitCode = 1;
});
