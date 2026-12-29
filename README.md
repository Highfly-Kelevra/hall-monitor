# Hall Monitor

[![Tests](https://github.com/Highfly-Kelevra/hall-monitor/actions/workflows/tests.yml/badge.svg)](https://github.com/Highfly-Kelevra/hall-monitor/actions/workflows/tests.yml)
[![Release](https://img.shields.io/github/v/release/Highfly-Kelevra/hall-monitor)](https://github.com/Highfly-Kelevra/hall-monitor/releases)
[![License: MIT](https://img.shields.io/badge/license-MIT-blue.svg)](LICENSE)

Measures the sticks of a controller or a gaming handheld, and gives games a corrected version.

![The page after a calibration. The grey line shows how far the sticks really get, the orange circle is what games see.](docs/page.png)

Hall effect sticks don't wear out, so many people build them into their handhelds. But they
measure a magnetic field, and that often leaves three faults that no setting can fix:

- **Some directions fall short.** The character walks on diagonals, although the stick is all
  the way at its edge.
- **The triggers move the sticks.** They contain magnets as well, so the camera jerks with every
  pull.
- **The center is off.** Without a large deadzone, the character drifts.

Hall Monitor measures all three in about a minute and calculates them away. Games see a virtual
controller with sticks that are perfectly round. It works with every kind of stick, not only with
Hall effect sticks.

## Windows

1. Download `hall-monitor-setup.exe` from the
   [latest release](https://github.com/Highfly-Kelevra/hall-monitor/releases/latest) and start it.
   Windows warns about programs that it doesn't know yet. Choose **More info** and **Run anyway**.
2. The setup also installs two drivers, unless you already have them.
   [ViGEmBus](https://github.com/nefarius/ViGEmBus) creates the corrected controller, and
   [HidHide](https://github.com/nefarius/HidHide) hides the original one from games. You don't have
   to wait for them: your browser opens, and you can [calibrate](#calibrate) in the meantime.
3. Restart Windows when the setup asks for it.

That's all. From now on, Hall Monitor works in the background and starts together with Windows, so
Steam and your games only ever see the corrected controller. You find the page with the settings in
the Start menu.

To get rid of it, remove Hall Monitor in the Windows settings. The original controller is back
right away.

## Linux

1. Download `hall-monitor-linux.tar.gz` from the
   [latest release](https://github.com/Highfly-Kelevra/hall-monitor/releases/latest) and unpack it.
2. Start `./hall-monitor` in a terminal. It corrects the sticks as long as it runs.
3. If you like it, let it run in the background and start with your computer. You find its page at
   <http://127.0.0.1:4255> then.

```sh
mkdir -p ~/.local/bin ~/.config/systemd/user
cp hall-monitor ~/.local/bin/
cp hall-monitor.service ~/.config/systemd/user/
systemctl --user enable --now hall-monitor
```

The program needs access to `/dev/uinput`. Systems with Steam usually allow that already. If the
page reports a problem, allow it with these commands:

```sh
echo 'KERNEL=="uinput", TAG+="uaccess", OPTIONS+="static_node=uinput"' |
  sudo tee /etc/udev/rules.d/60-hall-monitor.rules
sudo udevadm control --reload && sudo udevadm trigger /dev/uinput
```

Games still list the original controller, but it stays silent. If a game insists on it, tell the
game to ignore it. The link **Diagnosis** at the bottom of the page shows the two numbers of your
controller. For the numbers `0b05-1abe`, the launch options in Steam are:

```
SDL_GAMECONTROLLER_IGNORE_DEVICES=0x0b05/0x1abe %command%
```

## Calibrate

The page opens in your browser and works well on a touchscreen.

1. Press **Calibrate** and follow the seven steps: move both sticks once and let go of them, pull
   each trigger three times, and move each stick in circles, once normally and once with its trigger
   pulled.
2. Move the sticks around. The grey line is the original, the orange one the corrected version.
   Games already get the corrected one.

You only have to do this once. If you want the original back, switch off **Correct the sticks in
games**.

| Setting | What it does |
| --- | --- |
| Deadzone | Ignores small movements around the center. The calibration chooses a value that fits the noise of your sticks. |
| Full tilt at | How far you have to push a stick until it counts as fully tilted. |
| Wider diagonals | Some games look at each axis on its own and never run on a round diagonal. This setting moves the diagonals outwards, up to a square. |

## Good to know

- **Tested on:** an ROG Ally with Windows and Hall effect sticks. On Linux, it has only been tested
  with simulated controllers so far, so please
  [report](https://github.com/Highfly-Kelevra/hall-monitor/issues/new/choose) how it goes.
- **More than one controller:** Hall Monitor corrects the one that you have calibrated. Others that
  you plug in stay as they are.
- **Handhelds:** Many of them switch off their controller in desktop mode, and then the corrected one
  disappears as well. It is back in gamepad mode. If Armoury Crate on an ROG Ally asks about an
  external controller, keep the built-in one switched on, because Hall Monitor needs it.
- **Other deadzones:** Armoury Crate, for example, can have a deadzone for the sticks of an ROG Ally.
  It hides from the calibration where the sticks really rest, so set it to 0 first. If it changes
  later, the page tells you to calibrate again.
- **Steam:** If you have installed its Xbox Extended Feature Support Driver, uninstall it in Steam
  under **Settings > Controller** and restart Windows. This driver reads the original controller
  directly, so Steam would notice every button twice.
- **Buttons:** The virtual controller has the buttons of an Xbox controller, and vibration works.
  Motion sensors and touchpads are not passed on.
- **Online games:** Anti-cheat software may refuse virtual controllers. Check the rules of the game
  first.
- **Privacy:** The page can only be opened on your own device. Nothing is sent anywhere.

## Something doesn't work?

Click on **Diagnosis** at the bottom of the page and
[open an issue](https://github.com/Highfly-Kelevra/hall-monitor/issues/new/choose) with this text.

To build the program yourself, install [Go](https://go.dev/dl/) and run `go build`. There are no
other dependencies. To try it without a controller, start `hall-monitor -demo`: it simulates one
with typical faults. [CONTRIBUTING.md](CONTRIBUTING.md) explains how the code is organized.

## License

[MIT](LICENSE). The setup for Windows contains the drivers ViGEmBus and HidHide, which have
[their own licenses](setup/licenses.txt).
