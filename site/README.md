# The Spork site

The brochure site for rtxspork.com: plain HTML and CSS, no script. It reuses the tokens,
the faces and the element defaults of the workbench (`web/src/ui`).

## Build

Run `npm ci` in `web/` once, because the build copies the font files from there. Then:

    node site/build.mjs

The page is in `site/dist/index.html`. It opens from the folder.

The "Get it" part shows a release when you pass a release file:

    node site/build.mjs --release <file>

`node site/latest-release.mjs <file>` writes that file from the latest release on GitHub.
It is the only script of the site that uses the network.

## Check

    node site/check.mjs
    node --test "site/test/*.test.mjs"
    node site/a11y.mjs

`SITE_FORBIDDEN_TERMS` holds terms, one per line, that no file of the site may contain.
`--require-terms` makes the check fail when the list is empty.

## Screenshots

    node tools/site-shots/shoot.mjs workbench
    node tools/site-shots/shoot.mjs share
    node tools/site-shots/shoot.mjs site <folder outside the repository>

The screenshots show the workbench against the fake daemon of the tests, with invented
names and numbers. They need Edge or Chrome. Set `SITE_BROWSER` to the program when the
script does not find it.
