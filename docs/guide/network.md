# Use the workbench from another device

This page shows you how to open the workbench on another device, such as a phone or a second
laptop. Spork makes a certificate authority of its own, called the certificate authority of Spork
(the authority in this guide). The device connects to the laptop over HTTPS.

## Before you begin

You need:

- Spork on the laptop, running.
- A workbench password of at least 12 characters.
- A network that connects the device to the laptop.
- The address of the laptop on your network.

Under WSL2: see [Reach Spork under WSL2 from another device](install.md#reach-spork-under-wsl2-from-another-device).

## Turn on network mode

1. On the laptop, run `spork password set`. Type the password twice.
2. On the **Settings** page, open **Gateway and network settings**.
3. Set **Workbench address** to **Every network address**, and select **Save**.
4. If another device reaches this machine through a forwarded port, such as Windows in front of WSL2,
   type the address of the forward in **Other addresses of this machine (optional)**, and select **Save**.
   The field appears only when **Every network address** is selected, which also turns on the network for
   the workbench. If you forward only the gateway, run `spork config set network.addresses 192.168.1.20`
   instead, as described in [Reach Spork under WSL2 from another device](install.md#reach-spork-under-wsl2-from-another-device).
5. Run `spork restart`. The change takes effect at the next start.

To set the address in a terminal instead, run `spork config set control.lan true`, then run `spork config set control.host 0.0.0.0`.

Spork keeps the workbench on this machine when no password is set.

## Get the address and the fingerprints

1. On the laptop, run `spork status`. Note the **Network** address, such as
   `https://192.168.1.20:8765/`.
2. On the laptop, run `spork cert show`. Note the fingerprint under **Workbench certificate**.
   The browser shows this fingerprint on the warning page.
3. In the same output, note the fingerprint under **Certificate authority of Spork**.
   A device that installs the authority can show this fingerprint.

The output looks like this, with placeholder values:

```
Certificate authority of Spork
  Fingerprint  AA:BB:...:FF
Workbench certificate
  Fingerprint  CC:DD:...:EE
```

The **Certificate** card under **Gateway and network settings** on the **Settings** page shows both fingerprints.

## Trust the workbench on the device

1. On the device, open the **Network** address from step 1 of the previous section.
2. The browser shows a warning, because the device does not trust the certificate yet. Do not sign in yet.
3. Open the certificate details that the warning page offers.
4. Find the SHA-256 fingerprint of the certificate. Compare it with the **Workbench certificate**
   fingerprint from `spork cert show`.
5. If the fingerprints differ, stop. Do not sign in.
6. If the fingerprints match, choose one:
   - Accept the warning for this device. The warning returns when the workbench certificate changes.
   - Install the authority on the device, as described in the next section.

The workbench certificate changes when Spork issues it again. Read the fingerprint again before you compare.

## Install the authority

1. Get the file. Choose one:
   - On the laptop, run `spork cert export spork-ca.crt`.
   - On the laptop, open **Gateway and network settings** on the **Settings** page. Select **Download the certificate of the authority** in the **Certificate** card.
2. Copy the file to the device by a means that you already trust, such as a cable or a sync folder
   that you already use. Do not download it through the workbench on the device.
3. Install the file on the device, using the steps in the table.
4. If the device shows a fingerprint during the install, compare it with the fingerprint under
   **Certificate authority of Spork** from step 3 of the previous section. Not every device shows a
   SHA-256 fingerprint.
5. Open the **Network** address on the device again. The device should open the workbench without a
   warning, but some devices refuse the certificate. See
   [A device refuses the certificate after the install](../troubleshooting.md#a-device-refuses-the-certificate-after-the-install).

On some devices, the authority appears under the name **Spork local authority**.

| System | Where to install and trust the file | Fingerprint shown during the install |
|---|---|---|
| Windows | Open the file, choose to install it, and place it in the store **Trusted Root Certification Authorities**. | A SHA-1 thumbprint. The SHA-256 fingerprint may not be shown. |
| macOS | Open the file in **Keychain Access**. Add it to a keychain, then set its trust to **Always Trust**. | Check the certificate view. Not every version shows a SHA-256 fingerprint. |
| iPhone and iPad | Install the profile in **Settings**. Then turn on full trust for the certificate under **Certificate Trust Settings**. | None. |
| Android | Install the file as a **CA certificate** in the security settings. Some apps do not use a CA certificate that you install. | None. |
| Firefox on a computer | In the certificate settings, under **Authorities**, import the file. Turn on trust for identifying websites. | Check the certificate view. Not every version shows a SHA-256 fingerprint. |

The names of these settings differ by version. Find the place that the table names in your version.

## Sign in

1. Open the **Network** address on the device.
2. Sign in with the workbench password.

The `https` address has its own session. A session of `http://127.0.0.1:8765` does not carry over to it.

## When the address changes

- Spork issues a new workbench certificate when the address of the laptop changes.
- A device that installed the authority should open the workbench without a warning.
- A device that only accepted the warning sees the warning again.
- Open the workbench by its IP address. A host name gets `forbidden_host` in network mode.

The firewall must allow the control port. Spork changes no firewall rule.

## Limits

- Spork has not been tested with every browser and device.
- Some devices refuse the certificate even after you install the authority. See
  [A device refuses the certificate after the install](../troubleshooting.md#a-device-refuses-the-certificate-after-the-install).
- The gateway stays on plain HTTP on the network. See
  [Security model](../security.md#what-https-protects).
