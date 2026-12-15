# ccleft GNOME Shell extension

Top-bar indicator and popup for a `ccleft serve` instance. It polls the
`/readings` JSON (see the main README, "Reading") and shows the lowest
remaining percentage across binding windows, with one popup row per
provider/account. Stale, unsupported and error readings are listed with their
`cause`. It is read-only and sends no credentials.

Supports GNOME Shell 45–49.

```
cd contrib/gnome-shell-extension
glib-compile-schemas ccleft@tuna-os.org/schemas
ln -s "$PWD/ccleft@tuna-os.org" ~/.local/share/gnome-shell/extensions/
gnome-extensions enable ccleft@tuna-os.org      # log out/in on Wayland the first time
gsettings --schemadir ccleft@tuna-os.org/schemas set \
  org.gnome.shell.extensions.ccleft url 'http://100.x.y.z:9464/readings'
```

`/readings` has no authentication (see Security in the main README); point the
URL at a loopback or tailnet address only. Not yet exercised on a live shell:
the schema XML, metadata and `summarize` logic were checked statically only.
