'use strict';

// The step page shows one action; the others are entries of the menu behind its three dots.
// moreAction opens that menu and gives the entry with that name.
async function moreAction(page, name) {
  await page.getByRole('button', {name: 'More actions', exact: true}).click();
  return page
    .getByRole('menu', {name: 'More actions', exact: true})
    .getByRole('menuitem', {name, exact: true});
}

module.exports = {moreAction};
