package store

import (
	"path"
	"strings"
)

// Rolecall looks some names up whether or not anything is there. On a disk that ignores
// letter case another spelling answers to them, so a restore keeps each one free for what
// had exactly that name in the backup. These lists are the one place that says which; the
// folders on the way to a name go with it.

// lookupNames are the names looked up at a place in the Workspace.
func lookupNames() []string {
	names := []string{
		legacyWorkspaceFile, brandFile, gitignoreFile, backupSeal,
		databaseName + "-journal", databaseName + "-wal", databaseName + "-shm",
		ActivityFile, activityKept, FeedbackFile, lastClientFile,
		lockFile, updateUseFile, updateWorkspaceID,
		path.Join(cvDir, attachedDir), path.Join(cvDir, outDir), path.Join(cvDir, previousDir),
		path.Join(jobsSegment, ArchiveDir), path.Join(jobsSegment, ManualSweepsDir),
		path.Join(jobsSegment, rolesFile), path.Join(jobsSegment, sweepReportFile),
	}
	for _, name := range ProfileDocuments() {
		names = append(names, path.Join(profileDir, name))
	}
	names = append(names, path.Join(profileDir, formAnswersFile))
	for _, name := range TemplateNames {
		names = append(names, path.Join(templatesDir, name))
	}
	for _, name := range legacyFileNames {
		names = append(names, path.Join(jobsSegment, name))
	}
	return names
}

// applicationLookups are the names looked up in an Application folder.
func applicationLookups() []string {
	names := []string{jdFile, fitFile, gapsFile, resumeFile, coverLetterFile, followUpFile, prepFile, answersFile, notesFile, metaFile}
	for _, name := range builtPDFs {
		names = append(names, path.Join(outDir, name))
	}
	for _, document := range attachedDocuments {
		names = append(names, path.Join(attachedDir, document))
	}
	for _, name := range documentFiles {
		names = append(names, path.Join(previousDir, name))
	}
	for _, name := range sentLookups() {
		names = append(names, path.Join(sentDir, name))
	}
	return names
}

// sentLookups are the names looked up in sent/, or in the folder that becomes it.
func sentLookups() []string {
	names := append([]string{sentManifest, formRecordFile, ownerSubmittedMark}, sentFiles...)
	for _, name := range builtPDFs {
		names = append(names, path.Join(outDir, name))
	}
	for _, document := range attachedDocuments {
		names = append(names, path.Join(attachedDir, document))
	}
	return names
}

// reservedPaths are the paths a restore of names keeps free: every name looked up, each
// CV's kept copy, and the exact form of a name whose ending or digits are spelled otherwise. recorded are the paths
// that the records lead to.
func reservedPaths(names, recorded []string) []string {
	found := lookupNames()
	apps, sent := map[string]bool{}, map[string]bool{}
	for i, list := range [][]string{names, recorded} {
		for _, name := range list {
			parts := strings.Split(name, "/")
			if len(parts) < applicationDepth || parts[0] != jobsSegment || parts[1] == ManualSweepsDir {
				continue
			}
			// Among names, only what holds something is known to be a folder.
			if i == 0 && len(parts) == applicationDepth {
				continue
			}
			apps[path.Join(parts[:applicationDepth]...)] = true
			if len(parts) > applicationDepth && strings.HasPrefix(parts[applicationDepth], submissionPrefix) {
				sent[path.Join(parts[:applicationDepth+1]...)] = true
			}
		}
	}
	for app := range apps {
		for _, name := range applicationLookups() {
			found = append(found, path.Join(app, name))
		}
	}
	for dir := range sent {
		for _, name := range sentLookups() {
			found = append(found, path.Join(dir, name))
		}
	}
	for _, name := range names {
		dir, base := path.Split(name)
		ext := path.Ext(base)
		exact := dir + strings.TrimSuffix(base, ext)
		switch {
		case dir == cvDir+"/" && ext == documentExt:
			// What the next replacement of the CV writes over.
			found = append(found, path.Join(cvDir, previousDir, base))
		case dir == cvDir+"/" && strings.EqualFold(ext, documentExt):
			found = append(found, exact+documentExt)
		case builtHere(dir) && ext != pdfExt && strings.EqualFold(ext, pdfExt):
			// A build names its PDF for the Owner and the role, and writes it here.
			found = append(found, exact+pdfExt)
		case strings.HasPrefix(dir, versionsDir+"/") && snapshotName.MatchString(strings.ToLower(base)):
			found = append(found, dir+strings.ToLower(base))
		}
	}
	return found
}

// builtHere reports the out/ of an Application folder or cv/out/<stem>, with its closing slash.
func builtHere(dir string) bool {
	parts := strings.Split(dir, "/")
	if len(parts) == 4 && parts[0] == cvDir { //nolint:mnd // cv, out, the stem and the empty end
		return parts[1] == outDir
	}
	return len(parts) == applicationDepth+2 && parts[0] == jobsSegment && parts[applicationDepth] == outDir
}
