#!/usr/bin/env bash
# Pure-Java checks; do not require an Android device and are not Android UI QA.
set -euo pipefail
cd "$(dirname "$0")/../../.."
source tools/cloud-env.sh
WORK="$(mktemp -d)"
trap 'rm -rf -- "$WORK"' EXIT
BASE=platform/android/app/src/main/java/org/offlinebridge/app
javac -d "$WORK" "$BASE/SafeFiles.java" "$BASE/MirrorLedger.java" "$BASE/MirrorFiles.java" "$BASE/OfferReview.java" "$BASE/InterfacePreference.java" platform/android/tests/SafeFilesTest.java platform/android/tests/MirrorLedgerTest.java platform/android/tests/OfferReviewTest.java platform/android/tests/InterfacePreferenceTest.java "$BASE/LinkedReview.java" platform/android/tests/LinkedReviewTest.java "$BASE/LocalActionDeadline.java" platform/android/tests/LocalActionDeadlineTest.java platform/android/tests/InboxVisitTest.java
java -cp "$WORK" org.offlinebridge.app.SafeFilesTest
java -cp "$WORK" org.offlinebridge.app.MirrorLedgerTest

java -cp "$WORK" org.offlinebridge.app.OfferReviewTest
java -cp "$WORK" org.offlinebridge.app.InterfacePreferenceTest
java -cp "$WORK" org.offlinebridge.app.LinkedReviewTest

java -cp "$WORK" org.offlinebridge.app.LocalActionDeadlineTest
java -cp "$WORK" org.offlinebridge.app.InboxVisitTest
