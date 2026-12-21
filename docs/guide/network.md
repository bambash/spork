# Use the workbench from another device

This page shows you how to open the workbench on another device, such as a phone or a second
laptop. The device connects to the laptop over HTTPS.

## Before you begin

You need:

- Spork on the laptop, running.
- A workbench password of at least 12 characters.
- A network that connects the device to the laptop.
- The address of the laptop on that network, which you get in step 4 below.

## Turn on network mode

1. Set a password. Run `spork password set`, and type the password twice.
2. Set the address. Choose one:
   - On the **Settings** page, under **Workbench address**, choose **Every network address**, then save.
   - Or run these commands:

     ```
     spork config set control.lan true
     spork config set control.host 0.0.0.0
     ```

3. Restart Spork. Run `spork restart`. The change takes effect at the next start.

Spork keeps the workbench on this machine when no password is set.

## Get the address and the fingerprint

4. On the laptop, run `spork status`. Note the **Network** address, such as
   `https://192.168.1.20:8765/`.
5. Run `spork cert show`. Note the fingerprint of the **Certificate authority of Spork**.

The fingerprint looks like this:

```
Certificate authority of Spork
  Fingerprint  AA:BB:...:FF
```

The **Certificate** card on the **Settings** page shows the same fingerprint.

## Trust the workbench on the device

6. On the device, open the **Network** address. The browser shows a warning, because the device
   does not trust the certificate yet.
7. Open the certificate view of the browser. Find **Spork local authority**, which signs the
   workbench certificate. Compare its SHA-256 fingerprint with the one from `spork cert show`.
8. If the fingerprints differ, stop. Do not sign in.
9. If they match, choose one:
   - **Accept the warning** for this device. The warning returns when the certificate of the
     workbench changes, such as when the address of the laptop changes.
   - **Install the certificate of the authority** on the device. The device then trusts the
     workbench without a warning. Continue with the next section.

Spork has not been tested with every browser and device. Check the fingerprint before you trust
a device.

## Install the certificate of the authority

10. Get the file. Choose one:
    - Run `spork cert export spork-ca.crt` on the laptop, and copy the file to the device.
    - On the **Settings** page, under **Certificate**, choose **Download the certificate of the
      authority**.

11. Install the file on the device. Use the steps for the device:

| System | Where to install the certificate |
|---|---|
| Windows | Open the file, choose to install it, and place it in the store **Trusted Root Certification Authorities**. |
| macOS | Open the file in **Keychain Access**. Add it to a keychain, then set its trust to **Always Trust**. |
| iPhone and iPad | Install the profile in **Settings**. Then turn on full trust for the certificate under **Certificate Trust Settings**. |
| Android | Install the file as a **CA certificate** in the security settings. Some apps do not use a CA certificate that you install. |
| Firefox on a computer | In the certificate settings, under **Authorities**, import the file. Turn on trust for identifying websites. |

The names of these settings differ by version. Find the place that the table names in your version.

## Sign in

12. Open the **Network** address on the device, and sign in with the workbench password.

The `https` address has its own session. A session of `http://127.0.0.1:8765` does not carry over
to it.

## When the address changes

- When the address of the laptop changes, Spork issues a new workbench certificate by itself.
- A device that installed the certificate of the authority stays trusted.
- A device that only accepted the warning shows the warning again.
- Open the workbench by its IP address. A host name does not work in network mode.

The firewall must allow the control port. Spork changes no firewall rule.

## Limits

- Spork has not been tested with every browser and device.
- Some devices refuse the certificate even after you install the certificate of the authority.
  See [A device refuses the certificate after the install](../troubleshooting.md#a-device-refuses-the-certificate-after-the-install).
- The gateway stays on plain HTTP on the network. See
  [Security model](../security.md#on-the-network).
