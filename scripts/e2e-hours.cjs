'use strict';

// Different working hours on different days. Settings › Working hours has the choice Simple or Advanced: two
// rows are entered and saved, the status and Prompts say them, and Simple takes one of them back. The same at
// 1440 px and at 390 px, with a picture of every state. Nothing here depends on the hour or the weekday in
// which it runs: it never asks whether the hours are open, when they close or which date comes next.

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
const forms = ['Simple', 'Advanced'];
const quickChoices = ['Every day', 'Sun-Thu', 'Weekdays', 'Weekend'];
// The hours the service starts with. Its chain and its inbox are empty, so no run starts in them.
const simple = {days: sunToThu, start: '17:00', stop_after: '07:30', timezone: 'UTC'};
// The two rows that are entered: as the service stores them, and as the pages say them.
const rows = ['Sun-Thu 18:30-07:30', 'Fri-Sat 00:00-23:00'];
const words = ['Sun–Thu 18:30–07:30', 'Fri–Sat 00:00–23:00'];
const first = {days: sunToThu, start: '18:30', stop: '07:30'};
const second = {days: friSat, start: '00:00', stop: '23:00'};

const field = (scope, name) => scope.getByLabel(name, {exact: true});
const choice = (page) => role(page, 'group', 'Hours');
const row = (page, number) => role(page, 'group', 'Hours ' + number);
const formNote = (page) => page.locator('[data-form-note]');
const rowsWords = (page) => page.locator('[data-hours-words]');
const unsaved = (page) => role(page, 'region', 'Unsaved changes');

// says waits until the element holds the text, and then checks that it holds nothing else.
async function says(locator, text) {
  await locator.filter({hasText: text}).waitFor();
  assert.equal((await locator.innerText()).trim(), text);
}

// Which of the named buttons in scope are pressed.
async function pressedOf(scope, names) {
  const states = await Promise.all(
    names.map((name) => button(scope, name).getAttribute('aria-pressed')),
  );
  return names.filter((_, index) => states[index] === 'true');
}

// The hours that scope shows: a row of Advanced, or the page itself in Simple.
async function hoursIn(scope) {
  return {
    days: await pressedOf(scope, weekdays),
    start: await field(scope, 'Start').inputValue(),
    stop: await field(scope, 'Stop after').inputValue(),
  };
}

async function hoursOfRow(page, number) {
  await row(page, number).waitFor();
  return hoursIn(row(page, number));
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

// The quick choices of the weekdays in scope: a row of Advanced, or the page itself in Simple.
const quickIn = (scope, label) =>
  quickChoices.map((name) => [`${name} of ${label}`, button(scope, name)]);

// What a finger presses in Simple, and in Advanced with two rows.
const formControls = (page) => forms.map((form) => [form, button(choice(page), form)]);
const simpleControls = (page) => [...formControls(page), ...quickIn(page, 'Simple')];
const advancedControls = (page) => [
  ...formControls(page),
  ['Add hours', button(page, 'Add hours')],
  ...[1, 2].flatMap((number) => [
    ['Remove hours ' + number, button(row(page, number), 'Remove hours ' + number)],
    ...quickIn(row(page, number), 'hours ' + number),
    ['Start of hours ' + number, field(row(page, number), 'Start')],
    ['Stop after of hours ' + number, field(row(page, number), 'Stop after')],
  ]),
];

// On a phone the choice, the quick choices of the weekdays, Remove, Add hours and the time fields are as high
// as a finger needs. The round weekday buttons follow the pointer and not the width, so they are not measured.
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

async function exercise(service, size) {
  const page = await service.context.newPage();
  const {goto, request} = helpers(service, page);
  const name = (state) => `hours-${state}-${size.width}`;
  const openSettings = async () => {
    await goto('settings');
    await choice(page).waitFor();
    assert.equal(
      await role(page, 'tab', 'Working hours').getAttribute('aria-selected'),
      'true',
      'Settings did not open on Working hours',
    );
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
  const question = role(page, 'alertdialog', 'Switch to Simple?');
  const askForSimple = async () => {
    await button(choice(page), 'Simple').click();
    await question.waitFor();
  };

  try {
    await page.setViewportSize(size);

    // 1. Hours without rows are Simple.
    await openSettings();
    assert.deepEqual(await pressedOf(choice(page), forms), ['Simple']);
    await says(formNote(page), 'Simple: the same hours on every chosen day.');
    assert.deepEqual(await hoursIn(page), {days: sunToThu, start: '17:00', stop: '07:30'});
    if (size === phone) await fingerHigh(name('simple'), simpleControls(page));
    await shot(page, name('simple'));

    // 2. Advanced begins with what Simple says as its one row. A second row takes the days that are left.
    await button(choice(page), 'Advanced').click();
    assert.deepEqual(await hoursOfRow(page, 1), {days: sunToThu, start: '17:00', stop: '07:30'});
    assert.deepEqual(await pressedOf(choice(page), forms), ['Advanced']);
    await says(formNote(page), 'Advanced: different hours on different days.');
    await field(row(page, 1), 'Start').fill(first.start);
    await button(page, 'Add hours').click();
    assert.deepEqual(await hoursOfRow(page, 2), {days: friSat, start: '18:30', stop: '07:30'});
    await field(row(page, 2), 'Start').fill(second.start);
    await field(row(page, 2), 'Stop after').fill(second.stop);
    await says(rowsWords(page), words.join(', '));
    // The picture of the week says in words that Thursday's hours run on into Friday's.
    await page.getByRole('img', {name: /Thu 18:30 to Fri 23:00/}).waitFor();
    if (size === phone) await fingerHigh(name('advanced'), advancedControls(page));
    await shot(page, name('advanced'));

    // 3. The rows are saved, and a page that is loaded anew opens on them.
    await save();
    await page.reload();
    await choice(page).waitFor();
    assert.deepEqual(await pressedOf(choice(page), forms), ['Advanced']);
    assert.deepEqual(await hoursOfRow(page, 1), first);
    assert.deepEqual(await hoursOfRow(page, 2), second);
    await says(rowsWords(page), words.join(', '));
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
    await heading(page, 'The chain is empty').waitFor();
    await says(hours(page).locator('[data-week-words]'), words.join(', ') + '.');
    await shot(page, name('prompts'));

    // 6. Simple has one set of hours, so going back with two rows asks which one it keeps.
    await openSettings();
    assert.deepEqual(await pressedOf(choice(page), forms), ['Advanced']);
    await askForSimple();
    for (const [index, text] of words.entries())
      assert.equal(
        await role(question, 'radio', text).isChecked(),
        index === 0,
        `${text} is ${index ? '' : 'not '}the chosen row`,
      );
    await says(question.locator('[data-lost]'), `Removed when you save: ${words[1]}.`);
    await shot(page, name('back'));
    await button(question, 'Stay in Advanced').click();
    await question.waitFor({state: 'detached'});
    assert.deepEqual(await pressedOf(choice(page), forms), ['Advanced']);
    assert.deepEqual(await hoursOfRow(page, 1), first);
    assert.deepEqual(await hoursOfRow(page, 2), second);
    assert.equal(await unsaved(page).isVisible(), false, 'Stay in Advanced left a change to save');

    await askForSimple();
    await button(question, 'Switch to Simple').click();
    await question.waitFor({state: 'detached'});
    await field(page, 'Start').waitFor();
    assert.deepEqual(await pressedOf(choice(page), forms), ['Simple']);
    assert.deepEqual(await hoursIn(page), first);
    await save();
    const withoutRows = await statusWith('the first row alone', [rows[0]]);
    assert.deepEqual(withoutRows.schedule.windows, []);
    await shot(page, name('simple-again'));

    // The next width starts from the hours of the service again.
    await field(page, 'Start').fill(simple.start);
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
      'Working hours in rows were entered, saved, said on Prompts and taken back to Simple at desktop and phone widths.',
    );
  } finally {
    await browser.close();
  }
}

main().catch((error) => {
  console.error(error);
  process.exitCode = 1;
});
