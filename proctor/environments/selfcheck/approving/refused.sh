#!/bin/sh
. proctor/environments/selfcheck/approving/lib.sh

approved=proctor/approved/a
transcript=$approved/ONE.transcript.yaml
log=$approved/ONE.log
app ordered took
commit base
runs nothing-approved
mkdir -p $approved
sed 's/tea/another/' "$tmp/received/a/ONE.log" >$log
echo "== approved-log-made-since-the-run"
approves none ONE
rm $log
cp "$tmp/received/a/ONE.transcript.yaml" $transcript
echo '# another' >>$transcript
echo "== approved-transcript-made-since-the-run"
approves none ONE
cp "$tmp/received/a/"* $approved/
app 'ordered twice' gave
runs all-changed
cp -R "$tmp/received" "$tmp/kept"
put_back() {
	rm -rf "$tmp/received" proctor/approved
	cp -R "$tmp/kept" "$tmp/received"
	mkdir -p $approved
	cp "$tmp/approved/"* $approved/
}
mkdir "$tmp/approved" && cp $approved/* "$tmp/approved/"

refused() {
	put_back
	echo "== $1"
	sh -c "$2"
	approves "${3:-none}" "${4:-ONE}"
}
export approved transcript log tmp
refused approved-log-gone-since-the-run 'rm $log'
refused received-transcript-changed 'echo "# more" >>"$tmp/received/a/ONE.transcript.yaml"'
refused received-log-changed 'echo "INFO more" >>"$tmp/received/a/ONE.log"'
refused received-log-is-a-link 'mv "$tmp/received/a/ONE.log" "$tmp/other" && ln -s "$tmp/other" "$tmp/received/a/ONE.log"'
manifest() {
	refused "$1" "sed 's#$2#$3#' \"\$tmp/kept/manifest.json\" >\"\$tmp/received/manifest.json\""
}
manifest log-meant-for-another-file 'proctor/approved/a/ONE.log' 'proctor/env/up.sh'
manifest log-read-from-another-file '"a/ONE.log"' '"a/MANY.log"'
manifest transcript-meant-for-another-file 'proctor/approved/a/ONE.transcript.yaml' 'proctor/env/up.sh'

while_asked() {
	refused "$1" : "!$2" MANY | grep -E '^(==|proctor approve|approve)'
	find "$tmp/elsewhere" proctor/approved/ -type f | plain | LC_ALL=C sort
	[ ! -f "$tmp/elsewhere/f" ] || cat "$tmp/elsewhere/f"
	rm -rf "$tmp/elsewhere" proctor/approved
}
while_asked folder-became-a-link "mkdir $tmp/elsewhere && rm -r $approved && ln -s $tmp/elsewhere $approved"
while_asked upper-folder-became-a-link "mkdir -p $tmp/elsewhere/a && rm -r proctor/approved && ln -s $tmp/elsewhere proctor/approved"
while_asked folder-became-a-file "mkdir $tmp/elsewhere && rm -r $approved && echo x >$approved"
while_asked file-became-a-link "mkdir $tmp/elsewhere && echo kept >$tmp/elsewhere/f && ln -sf $tmp/elsewhere/f $approved/MANY.log"
while_asked folder-went-away "mkdir $tmp/elsewhere && rm -r proctor/approved"
