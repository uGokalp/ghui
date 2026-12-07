## Install

Requires a Mac with Apple silicon and the GitHub CLI (`brew install gh && gh auth login`).

1. Download `ghui-*-arm64.dmg` below, open it and drag **ghui** to Applications.
2. ghui is not notarized, so macOS says it is damaged and offers to move it to the Trash. Click **Cancel**, then run this in Terminal to clear the download's quarantine and sign the app locally:

   ```sh
   xattr -dr com.apple.quarantine /Applications/ghui.app && codesign --force --deep --sign - /Applications/ghui.app
   ```

3. Open ghui. Later versions install from the **Update** button in the app, without this step.
