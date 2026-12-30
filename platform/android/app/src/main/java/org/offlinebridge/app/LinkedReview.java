package org.offlinebridge.app;

import java.io.IOException;
import java.time.Instant;
import java.util.*;

/** A validated, immutable review of already-verified linked-folder bytes.
 * This client never constructs a destination, supplies file contents, changes
 * a grant, or invents a conflict choice. The Go engine owns each preview,
 * precondition, retained version and effect. Only exact offered choice enums
 * may cross the local API, after every page and explicit acknowledgements. */
final class LinkedReview {
    static final int PAGE_SIZE=12;
    static final String KEEP_BOTH="keep-both",KEEP_DELETION="keep-deletion",USE_PEER="use-peer",RESTORE_PEER="restore-peer";
    static final String EMPTY_HASH="e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855";
    static final class Row {
        final String original,originalPath,source,target,kind,reason,resolution;
        final OfferReview.Entry incoming,expected,primaryExpected;
        final List<String> choices;
        final boolean alreadyApplied;
        Row(String original,String originalPath,String source,String target,String kind,String reason,String resolution,
                OfferReview.Entry incoming,OfferReview.Entry expected,OfferReview.Entry primaryExpected,List<String> choices,boolean alreadyApplied){
            this.original=original;this.originalPath=originalPath;this.source=source;this.target=target;this.kind=kind;this.reason=reason;this.resolution=resolution;
            this.incoming=incoming;this.expected=expected;this.primaryExpected=primaryExpected;this.choices=choices==null?Collections.emptyList():Collections.unmodifiableList(new ArrayList<>(choices));this.alreadyApplied=alreadyApplied;
        }
        String defaultChoice(){return choices.isEmpty()?"":choices.get(0);}
    }
    static final class Plan {
        final String planId,profileId,offerId;
        final Instant expiresAt;
        final OfferReview.Snapshot receipt;
        final List<Row> rows;
        private final Map<String,Row> byOriginal;
        Plan(String planId,String profileId,String offerId,Instant expiresAt,OfferReview.Snapshot receipt,List<Row> rows){
            this.planId=planId;this.profileId=profileId;this.offerId=offerId;this.expiresAt=expiresAt;this.receipt=receipt;this.rows=Collections.unmodifiableList(new ArrayList<>(rows));
            Map<String,Row> index=new HashMap<>();for(Row row:this.rows)index.put(row.original,row);this.byOriginal=Collections.unmodifiableMap(index);
        }
        int pages(){return (rows.size()+PAGE_SIZE-1)/PAGE_SIZE;}
        List<Row> page(int i){if(i<0||i>=pages())throw new IllegalArgumentException("Unknown linked review page");return rows.subList(i*PAGE_SIZE,Math.min(rows.size(),(i+1)*PAGE_SIZE));}
        boolean current(Instant now){return now!=null&&expiresAt.isAfter(now);}
        Row row(String original){return byOriginal.get(original);}
        boolean choiceFits(Row row,String choice){
            if(!row.choices.contains(choice))return false;
            if(choice.equals(row.defaultChoice()))return true;
            // Off-default effects write an original name. Never change a
            // primary another listed action expects to retain or receive.
            for(Row other:rows)if(other!=row&&row.original.equals(other.target))return false;
            return true;
        }
    }
    static Plan checked(String planId,String profileId,String offerId,Instant expiresAt,Instant now,OfferReview.Snapshot receipt,List<Row> rows)throws IOException{
        if(planId==null||!planId.matches("[A-Za-z0-9_-]{16,96}")||receipt==null||!"completed".equals(receipt.status)||!receipt.linked()||!receipt.profileId.equals(profileId)||!receipt.id.equals(offerId)||expiresAt==null||now==null||!expiresAt.isAfter(now)||rows==null||rows.size()!=receipt.count||rows.isEmpty()||rows.size()>OfferReview.MAX_FILES)throw invalid("The linked review does not match the complete current receipt or has expired.");
        Map<String,OfferReview.Entry> files=new HashMap<>();for(OfferReview.Entry file:receipt.entries)files.put(file.path,file);
        Map<String,Row> targets=new HashMap<>();Set<String> sources=new HashSet<>();
        for(Row row:rows){
            if(row==null||row.kind==null||row.reason==null||row.reason.length()>4096||row.resolution==null||!Objects.equals(row.original,row.originalPath))throw invalid("Incomplete linked preview row.");
            SafeFiles.checkedRelative(row.original);SafeFiles.checkedRelative(row.target);SafeFiles.checkedRelative(row.source);
            OfferReview.Entry offered=files.remove(row.original);
            if(offered==null||!sources.add(row.source))throw invalid("Duplicate or unknown linked review path.");
            validFile(row.incoming,row.target);if(!sameBytes(offered,row.incoming))throw invalid("Staged file identity differs from the reviewed receipt.");
            if(row.expected!=null)validFile(row.expected,row.target);
            if(row.primaryExpected!=null)validFile(row.primaryExpected,row.original);
            Row prior=targets.putIfAbsent(row.target,row);
            // Go can reuse an existing byte-identical alternate that is also
            // another receipt member. Only two verified nonmutating skips
            // may share this exact name; every other overlap stays closed.
            if(prior!=null && !("skip".equals(prior.kind)&&"skip".equals(row.kind)&&!prior.alreadyApplied&&!row.alreadyApplied&&sameBytes(prior.incoming,row.incoming)&&sameBytes(prior.expected,row.expected)&&sameBytes(row.expected,row.incoming)))throw invalid("Overlapping linked destinations require individual review. Nothing was approved.");
            boolean originalTarget=row.original.equals(row.target),noChoice=row.choices.isEmpty();
            if(row.alreadyApplied){
                if(!"already-applied".equals(row.kind)||!noChoice||row.primaryExpected!=null||!(row.resolution.isEmpty()||USE_PEER.equals(row.resolution)||RESTORE_PEER.equals(row.resolution)))throw invalid("Invalid completed linked action.");
                continue;
            }
            if(!row.resolution.isEmpty())throw invalid("A prior nondefault intent cannot authorize a fresh change.");
            switch(row.kind){
                case "add":require(originalTarget&&noChoice&&row.expected==null&&row.primaryExpected==null);break;
                case "replace":require(originalTarget&&noChoice&&row.expected!=null&&row.primaryExpected==null&&!sameBytes(row.expected,row.incoming));break;
                case "keep-local":require(originalTarget&&noChoice&&row.expected!=null&&row.primaryExpected==null);break;
                case "keep-deletion":require(originalTarget&&row.expected==null&&row.primaryExpected==null&&row.choices.equals(Arrays.asList(KEEP_DELETION,RESTORE_PEER)));break;
                case "conflict":require(!originalTarget&&row.expected==null&&safeAlternates(row));break;
                case "skip":
                    require(row.expected!=null&&sameBytes(row.expected,row.incoming));
                    if(noChoice)require(row.primaryExpected==null);else require(!originalTarget&&safeAlternates(row));
                    break;
                default:throw invalid("This linked action needs the full workspace. No changes were approved.");
            }
        }
        if(!files.isEmpty())throw invalid("The linked preview omitted receipt files.");
        return new Plan(planId,profileId,offerId,expiresAt,receipt,rows);
    }
    private static boolean safeAlternates(Row row){return row.choices.equals(Arrays.asList(KEEP_BOTH,row.primaryExpected==null?RESTORE_PEER:USE_PEER));}
    private static void require(boolean valid)throws IOException{if(!valid)throw invalid("The linked preview contains an unsupported or ambiguous conflict choice. No changes were approved.");}
    private static IOException invalid(String reason){return new IOException(reason);}
    private static void validFile(OfferReview.Entry file,String expectedPath)throws IOException{
        if(file==null||!expectedPath.equals(file.path)||file.size<0||file.size>SafeFiles.MAX_FILE_SIZE||file.sha256==null||!file.sha256.matches("[0-9a-f]{64}")||file.size==0&&!EMPTY_HASH.equals(file.sha256))throw invalid("A linked file identity is incomplete.");
    }
    private static boolean sameBytes(OfferReview.Entry a,OfferReview.Entry b){return a!=null&&b!=null&&a.size==b.size&&a.sha256.equals(b.sha256);}
    static String choiceCaption(String value){switch(value){case KEEP_BOTH:return "Keep both versions";case KEEP_DELETION:return "Leave the original missing";case USE_PEER:return "Use peer version at original name";case RESTORE_PEER:return "Restore missing original from peer";default:return "";}}
    static String choiceNote(Row row,String value){switch(value){case KEEP_BOTH:return "Preserve the original as it is. Keep peer bytes separately at "+OfferReview.label(row.target)+".";case KEEP_DELETION:return "Do not recreate "+OfferReview.label(row.original)+". No file will be removed.";case USE_PEER:return "Replace only the reviewed original "+OfferReview.label(row.original)+". Retain its exact prior bytes for recovery; stop if the original changed.";case RESTORE_PEER:return "Recreate "+OfferReview.label(row.original)+" only if it is still absent. Never overwrite a file that appeared.";default:return "";}}
    static String effect(Row row){switch(row.kind){case "add":return "Add new file at reviewed name only if still absent";case "replace":return "Replace unchanged shared version; retain prior bytes";case "keep-local":return "Keep newer local file unchanged";case "keep-deletion":return "Do not recreate missing original";case "conflict":return "Preserve independent versions";case "skip":return "Identical verified copy already present";case "already-applied":return "Already reviewed; leave later local edits alone";default:return "Unavailable";}}

    static final class Session {
        final Plan plan;private final boolean[] viewed;private final Map<String,String> decisions=new LinkedHashMap<>();
        private boolean cancelled,approved,consumed;
        Session(Plan plan){this.plan=Objects.requireNonNull(plan);viewed=new boolean[plan.pages()];}
        int pages(){return viewed.length;}
        boolean viewed(int page){return page>=0&&page<viewed.length&&viewed[page];}
        boolean canOpen(int page){return !cancelled&&!approved&&page>=0&&page<viewed.length&&(page==0||viewed[page-1]);}
        boolean markVisible(int page){if(!canOpen(page))return false;viewed[page]=true;return true;}
        boolean complete(){if(cancelled)return false;for(boolean seen:viewed)if(!seen)return false;return true;}
        String selected(Row row){return decisions.getOrDefault(row.original,row.defaultChoice());}
        boolean choose(int page,String original,String choice){
            if(!canOpen(page))return false;Row row=plan.row(original);
            if(row==null||!plan.page(page).contains(row)||!plan.choiceFits(row,choice))return false;
            if(choice.equals(row.defaultChoice()))decisions.remove(original);else decisions.put(original,choice);return true;
        }
        int primaryChanges(){return decisions.size();}
        boolean canApprove(int page,boolean wholeAck,boolean primaryAck,Instant now){return !approved&&page==viewed.length-1&&wholeAck&&complete()&&(decisions.isEmpty()||primaryAck)&&plan.current(now);}
        boolean approve(int page,boolean wholeAck,boolean primaryAck,Instant now){if(!canApprove(page,wholeAck,primaryAck,now))return false;approved=true;return true;}
        /** Returns only exact nondefault choice enums from the immutable plan.
         * A failed stale check consumes this approval. No second commit retry. */
        Map<String,String> authorize(OfferReview.Snapshot fresh,boolean activeProfile,Instant now)throws IOException{
            if(!approved||cancelled||consumed)throw invalid("No complete linked review approved.");
            consumed=true;
            if(!activeProfile||!plan.current(now)||!plan.receipt.matches(fresh))throw invalid("The exact linked receipt changed or permission expired. Review again; no update was approved.");
            return Collections.unmodifiableMap(new LinkedHashMap<>(decisions));
        }
        void cancel(){cancelled=true;decisions.clear();}
    }
}
