# Moon mode

Moon mode is a second interface for NightAgent, beside the classic one.
The home is a night sky with one small moon for each page.
Choose a moon and its page opens in front of the sky.
The classic interface stays the default and is not changed by Moon mode: the same pages, the same data, the same saved work.

## Switch it on

| Way                                        | What it does                                                                              |
| ------------------------------------------ | ----------------------------------------------------------------------------------------- |
| Settings, Appearance, **Interface**        | Choose **Moon** or **Classic**. The page loads again in the other interface.              |
| The gear on the Moon home                  | Opens a panel with the same **Interface** choice, and the looks and options of Moon mode. |
| `?ui=moon` or `?ui=classic` in the address | Decides for this visit only. Nothing is stored.                                           |

The choice of the switch is remembered in this browser only, under the key `nightagent.interface` of its local storage. It is stored when the page really goes, so a switch you cancel changes nothing.
There is no setting on the server, so another browser, another profile or a private window starts in the classic interface.
The address parameter wins over the remembered choice.
If Moon mode cannot be loaded, the classic interface opens instead.

Switching loads the page again, on purpose.
The browser then asks before it drops an unsaved change, and nothing of the other interface stays in memory.

The choices of Moon mode itself (look, motion, plain view and the rest of the gear panel) are kept the same way, under the key `nightagent.moon`.

## Pages

The moons come from a list of pages that checks which pages exist.
A moon whose page is not in the build is not drawn, and the others share the sky.
There are four moons.

| Moon in Moon mode | Page in the classic interface           | Address it writes |
| ----------------- | --------------------------------------- | ----------------- |
| Runs              | Prompts, with its tabs Queue and Drafts | `#prompts`        |
| History           | Runs, and Reports                       | `#runs`           |
| Schedules         | Schedules                               | `#schedules`      |
| Logs              | Activity                                | `#activity`       |

Each moon can carry a short line of news, for example "2 running, 3 ahead" on Runs, "2 failed steps need you" on History or "Next at 08:00" on Schedules.
History counts the failed steps of every run, also of the one in progress; without any, it counts the other steps that the Queue lists under Needs attention.
Runs and History also name their tabs there, for example "Queue · Drafts". In the 3D view the lines show on the moon under the pointer, on the one with the focus, and on the one in front.
Logs has no line of its own.

The pages are the real pages of the classic interface, with their own tabs, saving and messages.
Settings has no moon; reach it with **All settings** in the gear panel.
Projects is a section of Settings, and its old address `#projects` opens that section.

**Runs** uses the tabs of the Prompts page, Queue and Drafts.
**History** has two tabs: **Runs**, the list of runs, and **Reports**, the steps whose report is ready, each linking to its report.
The Reports tab exists only in Moon mode; when the classic interface opens at the address `#reports`, it shows Runs.

## Addresses

The part after `#` is the address of the page, as in the classic interface, and it is what counts.
Moon mode also writes a readable name beside it and updates it as you move: `?ui=moon&page=runs&tab=drafts#prompts/waiting`.
The Moon home is `?ui=moon` with no `#`.

An address without a `#` is read once, when the page loads.
You can write one by hand, for example `?ui=moon&page=runs&tab=queue`.
If both are there, the part after `#` wins.

| `page=` in the address | Opens                |
| ---------------------- | -------------------- |
| `runs`, `queue`        | Runs, tab Queue      |
| `prompts`              | Runs, tab Drafts     |
| `history`              | History, tab Runs    |
| `reports`              | History, tab Reports |
| `schedules`            | Schedules            |
| `logs`, `activity`     | Logs                 |
| `settings`             | Settings             |
| `projects`             | Settings, Projects   |

`tab=` takes `queue` or `drafts` on Runs, and `runs` or `reports` on History.
An address that names no page shows "Page not found".
Addresses of the classic interface keep working, for example `#run/<id>` opens History.

## Keyboard, touch and screen readers

On the home:

- The arrow keys, Home and End move between the moons. Enter or Space opens the one in focus.
- The keys 1, 2 and 3 choose the look. They do nothing while you type, while a dialog is open or while a page covers the home.
- The pointer and the wheel turn the orbit, and a drag does the same on a touch screen. A click or tap on a moon opens it. The switch **The pointer turns the orbit** in the gear panel (Advanced) turns the lean toward the pointer off.
- Every moon is a real button with its name, its tabs, its line of news and its status as text, so a screen reader hears "Runs, Queue · Drafts, 2 running, 3 ahead" and not a picture. The sky itself is hidden from it.

Inside a page:

- Focus moves into the page, then to its title. When you leave, it returns to the moon you came from.
- **Esc**, the button in the title bar, a click on the NightAgent logo at the left of the title bar and the browser's Back all lead home the same way. Esc does nothing while a menu, a list box, an open details, the code editor or a search field with text has the focus, because those use the key themselves.
- If the page has unsaved work, leaving asks first, as in the classic interface. Going back to an empty address now asks too (see the changelog).
- The buttons of the Moon home and of the title bar are at least 44 px high. The controls inside a page are 44 px high below 800 px wide; on a wider screen they have the sizes of the classic interface, also on a touch tablet.
- Nothing scrolls sideways down to 390 px wide.

## Looks and options

Three looks, chosen in the gear panel or with the keys 1, 2 and 3. Blue night is the default, and Low poly loads only the small facets texture.

| Key | Look       |
| --- | ---------- |
| 1   | Realistic  |
| 2   | Blue night |
| 3   | Low poly   |

The gear panel has two levels, chosen at its top.

**Simple:**

- **Interface**: Classic or Moon.
- **Look**: the three looks.
- **Reduce motion**: System (follows the setting of the device), On or Off.
- **Plain view**: no 3D at all, for old or battery-powered devices.
- **All settings**: opens Settings.

**Advanced** adds:

- **Colour of the little moons** for the current look: Off, Soft or Full. Each look keeps its own.
- **Carving**: Soft, Normal or Deep.
- **Light**: Side, Normal or Front.
- **Speed of the transmission**: Calm, Normal or Fast. The transmission is the short opening of a page out of its moon.
- **The pointer turns the orbit**.

## When the sky is not drawn

- **Reduced motion.** With the system setting, or **Reduce motion** On, the sky is still, with no animation loop, and a page fades in within 180 ms.
- **No WebGL 2, or only software drawing.** The plain view is used: a picture and the same buttons, and the 3D code is not loaded. `?nowebgl` in the address asks for it. `?force` accepts software drawing and is meant for tests.
- **While it loads.** When the 3D view is not ready within a moment, the home shows the moons as the plain list and says that the 3D view is loading. You can use them at once; the orbit takes their place when it is ready.
- **A slow device.** The scene measures its frames. When they are late it draws fewer pixels: the pixel ratio steps down through 2, 1.5, 1.25, 1 and 0.75. When that is not enough, it switches to the plain view and says why. After 20 seconds without input it draws every second frame.
- **A hidden tab, or a page in front.** Nothing is drawn while the tab is hidden or while a page covers the home.
- **A lost graphics context.** The scene is built again; a second loss within a minute gives the plain view.
- **Leaving.** When the home goes away, the scene frees its textures and geometry.

## Size

The classic interface loads no Moon code.
A build check fails if the first load of the classic interface contains Moon mode, the sheep or three.js.
Sizes are compressed (gzip), as in the limit of the first load.

| What                                | Size                                          |
| ----------------------------------- | --------------------------------------------- |
| Classic first load before Moon mode | 124,153 bytes in 21 files                     |
| Classic first load with Moon mode   | 124,922 bytes in 21 files                     |
| Limit of the classic first load     | 204,800 bytes                                 |
| Moon shell, home and plain view     | 26,412 bytes in 8 files                       |
| three.js and the scene              | 148,008 bytes (584,277 bytes raw)             |
| Textures: colour, relief, facets    | 215,734 + 330,506 + 38,726 bytes (WebP files) |
| Still pictures of the three looks   | 53,996 + 56,780 + 14,786 bytes (WebP files)   |

The first-load numbers come from one measurement of the final build, with the same compressor for both.
Moon mode adds 769 bytes to the classic first load (the limit for added code was 1,024 bytes).
The Moon load is what only Moon mode requests on top of the classic files: its code and style, and the shared dialog, tabs and switch controls.
Three.js is loaded after that, and only when the 3D home is drawn.

## Decisions and limits

- The transmission uses the Web Animations API of the browser, not the GSAP library. It has the same moments, easings and reversal, costs no bytes and raises no licence question.
- The prototype's switch between five and eight moons is not built. The layout has seats for the four pages.
- No weak laptop and no real phone was measured. The frame rate was measured on one desktop PC with a graphics card while another program was running. The governor and the plain view are the safety net for slow devices.
- The browser test runs the real service with a fake agent, in Chromium only. Firefox and Safari are still untried.
- A page opened again from the home starts at its top; its scroll position is not restored.
- One Go change: the server now serves `.webp` files as `image/webp`.

## Credits

Moon images: NASA's Scientific Visualization Studio, Ernie Wright (USRA), Noah Petro (NASA/GSFC), from the NASA CGI Moon Kit.
The 3D scene uses [three.js](https://threejs.org/) (MIT); the licence text is in `LICENSES/three.txt`.
