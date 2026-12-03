# Interface

Pages are server-rendered in the request language (see
[Localization](localization.md)), with the formal register. Signed-in tenant
pages share one application shell: a 260 px sidebar with the brand, the
primary actions (new conversation, search with `Ctrl K`), the scrolling
history, whose entries open a menu (rename, export, delete), the day's budget
and the account menu (the organizations from two on, the management pages the
roles permit, usage, theme, tenant console, sign-out). Collapsed, it is a
52 px rail of icons with tooltips, kept by the `sidebar_state` cookie; below
768 px it becomes a 300 px sheet. Pages outside an organization (the
organization choice and the tenant console) show in the sidebar the last
organization visited, kept by the `last_organization` cookie
(`__Host-last_organization` outside development) and checked against the
person's memberships on every use, else the first organization they belong
to; without a membership the sidebar shows none. Sign-in, tenant choice and notices use a centered card; the platform
console has its own header. Every shell names the configured brand and links
to the source code, as the AGPL requires. Every action works without
JavaScript: form choices are native selects, and the account menu falls back
to plain links, repeated in the main region on narrow screens.
