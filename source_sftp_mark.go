package main

import "strings"

// sftpRanMark ends the name of a claimed file whose text ran and that only waits
// for its rest: x.md becomes x.md.ran in its claim folder. Only names that end in
// .md are claims, so such a file is none any more, for no NightAgent and no source
// ID: no list shows it, and neither its chain nor a new prompt of its name waits.
// Its own source still settles it at the next Begin, as the prompt x.md. When no
// run of it is known there, it is kept in replaced, because the mark says that it ran.
//
// The name is safe with a release that does not know the mark. Another NightAgent
// of that kind counts only .md too. One that settles this very claim finds no run
// with a prompt x.md.ran, so it deletes nothing and moves the file to the folder
// under this name, where it is no prompt and never runs.
const sftpRanMark = ".ran"

// sftpPromptOf is the name of the prompt that a claimed file has or had.
func sftpPromptOf(file string) string {
	if name, marked := strings.CutSuffix(file, sftpRanMark); marked && strings.HasSuffix(name, ".md") {
		return name
	}
	return file
}

// sftpMarkRan gives a claimed file its mark. It may fail, such as for a name that
// gets too long: without the mark the file is held like every claim, which is
// safe, and the next Begin tries again.
//
// The rename is the atomic one where the server has it: OpenSSH does the plain
// one as link and unlink, so a cut between them leaves both names. It may replace,
// but there is nothing to replace: the folder is of this claim alone, and x.md.ran
// only ever comes from x.md there.
func sftpMarkRan(conn *sftpConn, folder, file string) {
	if sftpPromptOf(file) != file {
		return
	}
	from, err := sftpBelow(folder, file)
	if err != nil {
		return
	}
	to, err := sftpBelow(folder, file+sftpRanMark)
	if err != nil {
		return
	}
	_ = conn.renameClaim(from, to)
}
