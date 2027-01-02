# Move from WSL to Windows

Rolecall for Windows does not open a Workspace inside WSL (a `\\wsl$` or `\\wsl.localhost`
folder, or a drive or link that leads there), and changes nothing in it. To move:

1. Close your AI client. In WSL, open Rolecall and go to **More › Settings › Backup and
   export**. Under **Back up**, choose a parent folder and use **Save backup**.
   In Browser mode, enter the full path to a new local folder instead.
2. Copy the whole backup folder to Windows, to a folder that does not exist yet. From a WSL
   terminal, put your own two paths in the quotes. This keeps file names and times, and stops
   if the destination is already there:

   ```sh
   from="/home/YOU/rolecall-backup"
   to="/mnt/c/Users/YOUR-NAME/Documents/rolecall-backup-from-wsl"
   [ ! -e "$to" ] && cp -r --preserve=timestamps "$from" "$to"
   ```

3. In Rolecall for Windows, go to **More › Settings › Backup and export**. Under **Restore a
   copy**, use **Choose existing backup…** to select that folder. Use **Choose restore parent…**
   to select a local Windows folder, then **Restore a copy**.
   If the app shows no Settings, use **Create new Workspace** first.
4. Open the restored folder with **More › Settings › Folders and editor › Switch
   Workspace…**, then connect your AI client to the Windows app.

The copy in WSL stays as it is, so keep working in only one of the two.

Windows cannot keep some names that Linux can, such as `notes:old.md`, `CON` or a name ending
in a dot. Restore gives a safe name only to a file Rolecall does not use, and saves the list of
every rename in a `-renamed-files.txt` file beside the restored folder. A Track keeps its name,
such as `Go: Backend`, and only its folder is renamed.

Restore never renames a file Rolecall uses, such as a CV, a Document or a sent file. If two of
them clash, or Windows cannot keep one's name, restore makes nothing and names them. Rename one
in your WSL Workspace, save another backup and restore that.

A Windows or Mac folder usually cannot hold two names that differ only in letter case, such as
`a.md` and `A.md`. Rename one of them before you save the backup, or the copy in step 2 keeps
only one and restore says which file is missing. If Rolecall uses neither file, you can instead
skip the copy. In the Windows app, use **Choose existing backup…** to select the backup
under `\\wsl.localhost\` or `\\wsl$\`. Only the native picker can select a WSL backup.
Restore only reads it and gives one of the two files another name.
