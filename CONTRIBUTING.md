# Contributing

Bug reports, reports about controllers and pull requests are welcome.

## How the code is organized

| Folder | Contents |
| --- | --- |
| `internal/pad` | Real and virtual controllers, separately for Windows and Linux. |
| `internal/calib` | The mathematics: what the calibration measures and how it corrects the sticks. |
| `internal/demo` | A simulated controller with typical faults, for the demo and for the tests. |
| `internal/app` | Connects the controller, the calibration and the correction. |
| `internal/web` | The page in the browser. |
| `internal/service` | Runs the program in the background of Windows. |
| `setup` | The setup for Windows, and the settings for the background service on Linux. |

Each folder in `internal` only uses the ones above it.

## Tests

```sh
go vet ./...
go test ./...
```

The simulated controller knows where its thumbs really are. So the tests can check the whole
calibration against the truth.

On Linux, the tests in `internal/pad` create real devices and need access to `/dev/uinput`. Without
it, they are skipped. To run them, use `sudo go test ./internal/pad`.

For the page, start `go run . -demo`. It works without a controller and doesn't change any saved
calibration.

## Pull requests

- Keep each pull request to one topic.
- Add a test if you change how something is measured or corrected.
- If a change depends on a certain controller, mention which one you tested.
