# Microsoft Store package

`build.ps1` builds MSIX packages for x64 and arm64. They are **not signed on purpose**: the
Store signs a package after certification, so no certificate is needed.

## Submitting

1. Reserve the name in [Partner Center](https://partner.microsoft.com/dashboard) and open
   **Product identity**.
2. Build with the three values shown there:

   ```powershell
   ./packaging/msix/build.ps1 -Version 1.0.0 -IdentityName '<Package/Identity/Name>' -Publisher '<Package/Identity/Publisher>' -PublisherDisplayName '<PublisherDisplayName>'
   ```

3. Upload both files from `dist\msix`.
4. Partner Center asks why the restricted capabilities are needed:
   - `runFullTrust`: bc is a console program that works with the user's files and starts
     their shell, editor and other tools.
   - `unvirtualizedResources`: bc is a file manager. Files the user copies into AppData must
     be real files that other programs see and that stay when bc is uninstalled. The same
     goes for the registry, for programs started from bc's terminal.

Submitting makes the app public only if the listing's visibility says so; choose a private
audience to test first. The source code is not part of the package.

## Trying it locally

With developer mode on (Settings > System > For developers), no signature is needed:

```powershell
Add-AppxPackage -Register dist\msix\stage-x64\AppxManifest.xml
```

`bc` then works in every terminal. To remove it again:

```powershell
Get-AppxPackage <Package/Identity/Name> | Remove-AppxPackage
```

## Good to know

- Settings stay in `~\.config\bc`, shared with a bc installed any other way.
- Every upload needs a higher version. The version has three numbers and starts at 1.0.0;
  the Store keeps the fourth.
- The package requires Windows 10 2004 or later.
