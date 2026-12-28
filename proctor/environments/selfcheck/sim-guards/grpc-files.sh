#!/bin/sh
. proctor/environments/selfcheck/sim-guards/pay.sh
edited removed
rm "$folder/pay.yaml"
listed
edited moved
mkdir "$folder/vendor"
mv "$folder"/*.* "$folder/vendor/"
sed 's#sims/pay#sims/vendor/pay#' "$base/proctor/proctor.yaml" >proctor/proctor.yaml
shown
edited moved-and-looser
change pay.yaml 's/X-Region: eu, //'
mv "$folder/pay.yaml" "$folder/paid.yaml"
sed 's/pay.yaml/paid.yaml/' "$base/proctor/proctor.yaml" >proctor/proctor.yaml
shown
edited not-named
sed 's/, file: [^ ]*//' "$base/proctor/proctor.yaml" >proctor/proctor.yaml
change pay.yaml 's/X-Region: eu, //'
shown
refused() {
	edited "$1"
	change pay.yaml "$2"
	shown
}
refused unknown-key 's/^routes:/answers: []\
routes:/'
refused unknown-key-in-route 's/^    respond: { status/    response: { status/'
refused unknown-key-in-match 's/method: WatchCharge/method: WatchCharge, host: a/'
refused another-version 's/version: 1/version: 2/'
refused id-twice 's/id: charged/id: declined/'
refused no-id 's/id: watch/id:/'
refused no-method 's/, method: WatchCharge//'
refused bad-pattern 's/Bearer .+/Bearer (/'
edited no-routes
change pay.yaml '/^routes/,$d'
echo 'routes: []' >>"$folder/pay.yaml"
shown
