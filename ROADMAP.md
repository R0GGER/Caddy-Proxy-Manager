# Roadmap

Features planned for upcoming versions of CPM. Plans can change; items are not listed in any particular order.

## Single sign-on via a central login domain

Log in once on a central login domain (for example `login.example.com`) and get access to the CPM backend (admins) and to every host whose access rule allows you.
Hosts and the backend redeem a short-lived, one-time code from the login domain, so the login cookie never reaches the apps behind your hosts.
Permissions are still checked on every request, and logging out in one place ends the shared login everywhere.
Rules with a shared password keep their own login page, and `/login?local=1` and `CPM_SSO=off` remain as an emergency way in.

## Two-factor authentication (2FA)

An extra login step with a one-time code from an authenticator app, for the CPM backend and for access rules that use CPM users.
This protects accounts even when a password leaks.

## More file server templates

Additional templates for File Server hosts, next to the existing photo gallery and Markdown wiki.
This still needs some research into which templates are feasible and actually useful.

## More useful snippets

More ready-to-use snippets in the built-in catalog, which you can enable with a single click.


---

# Done!

## Mobile view 

A layout of the CPM backend that stays usable on phones and small tablets.
Navigation, host lists, forms and tables should fit a narrow screen, so you can check hosts, certificates and logs without a desktop browser.

## Popovers for headers, snippets and plugins

In the host lists, the **Headers / Snippets / Plugins** column now shows a few badges followed by a counter such as `+4`.
A popover on that column will list every header set, snippet and plugin of a host, grouped by type, for a clearer overview without opening the host.