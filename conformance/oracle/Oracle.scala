import java.io.PrintStream
import java.math.BigInteger
import java.nio.ByteBuffer
import java.nio.file.{Files, Path}

import ch.qos.logback.classic.{Level, Logger}
import com.google.common.primitives.Ints
import com.typesafe.config.{Config, ConfigFactory, ConfigRenderOptions, ConfigValueFactory}
import io.circe.{Decoder, Json}
import io.circe.parser.parse
import io.circe.syntax._
import org.ergoplatform.{ErgoAddressEncoder, ErgoBox, ErgoTreePredef, Version}
import org.ergoplatform.http.api.ApiCodecs
import org.ergoplatform.mining.{AutolykosPowScheme, AutolykosSolution, groupElemToBytes}
import org.ergoplatform.mining.difficulty.{DifficultyAdjustment, DifficultySerializer}
import org.ergoplatform.{DataInput, ErgoBox, ErgoHeader, ErgoLikeContext, ErgoLikeTransaction, Input}
import org.ergoplatform.consensus.ProgressInfo
import org.ergoplatform.modifiers.{BlockSection, ErgoFullBlock}
import org.ergoplatform.modifiers.history.{ADProofs, ADProofsSerializer, BlockTransactionsSerializer}
import org.ergoplatform.modifiers.history.extension.{Extension, ExtensionSerializer}
import org.ergoplatform.modifiers.history.header.{Header, HeaderSerializer}
import org.ergoplatform.modifiers.mempool.{ErgoTransaction, ErgoTransactionSerializer}
import org.ergoplatform.nodeView.ErgoContext
import org.ergoplatform.nodeView.history.ErgoHistory
import org.ergoplatform.nodeView.state.{ErgoState, ErgoStateContext, UtxoState, VotingData}
import org.ergoplatform.sdk.wallet.protocol.context.TransactionContext
import org.ergoplatform.settings.{Algos, CheckpointSettings, ErgoSettings, ErgoSettingsReader, ErgoValidationSettings, ErgoValidationSettingsUpdate, ErgoValidationSettingsUpdateSerializer, MainnetLaunchParameters, Parameters, ValidationRules}
import org.ergoplatform.utils.ScorexEncoder
import org.ergoplatform.validation.{ModifierError, ParentHeaderNotFoundError, ValidationState}
import org.ergoplatform.wallet.boxes.ErgoBoxSerializer
import org.ergoplatform.wallet.interpreter.ErgoInterpreter
import org.ergoplatform.wallet.protocol.context.InputContext
import org.slf4j.LoggerFactory
import scorex.crypto.authds.{ADDigest, ADKey, ADValue, LeafData, SerializedAdProof}
import scorex.crypto.authds.avltree.batch.{BatchAVLProver, BatchAVLVerifier, Insert, InsertOrUpdate, Lookup, Operation, Remove, RemoveIfExists, Update, UpdateLongBy}
import scorex.crypto.authds.merkle.serialization.BatchMerkleProofSerializer
import scorex.crypto.hash.{Blake2b256, CryptographicHash, Digest32, Sha256}
import scorex.util.{ByteArrayBuilder, ModifierId}
import scorex.util.serialization.{Reader, Serializer, VLQByteBufferReader, VLQByteBufferWriter, Writer}
import sigma.{Coll, Colls, Evaluation, VersionContext}
import sigma.ast.{DeserializationSigmaBuilder, ErgoTree, EvaluatedValue, JitCost, MethodsContainer, SCollection, SOption, SType, STuple}
import sigma.crypto.CryptoFacade
import sigma.data.{AvlTreeData, CAvlTree, CBigInt, CBox, CGroupElement, CHeader, CSigmaProp, CUnsignedBigInt, SigmaBoolean}
import sigma.interpreter.{ContextExtension, ProverResult}
import sigma.serialization.{ConstantSerializer, ErgoTreeSerializer, GroupElementSerializer, SigmaSerializer, ValueSerializer}
import sigmastate.crypto.{GF2_192, GF2_192_Poly}
import sigmastate.eval.CPreHeader
import sigmastate.interpreter.{CErgoTreeEvaluator, CostAccumulator, Interpreter}

import scala.collection.JavaConverters._
import scala.util.{Failure, Success, Try}

/**
  * Answers questions about the reference node by calling its own classes.
  *
  * Reads one JSON request per line and writes one JSON response per line. Every response repeats the
  * request's "name". README.md documents the operations.
  */
object Oracle extends ApiCodecs {

  private type ReferenceSerializer[T] = Serializer[T, T, Reader, Writer]

  private val networks = Seq("mainnet", "testnet", "devnet")

  def main(args: Array[String]): Unit = {
    silenceLogs()
    // Standard output carries the responses, and the interpreter prints to it.
    val responses = Console.out
    Console.withOut(Console.err)(answer(responses))
  }

  private def answer(responses: PrintStream): Unit =
    scala.io.Source.stdin.getLines().filter(_.trim.nonEmpty).foreach { line =>
      val request = orThrow(parse(line))
      val name = field[String](request, "name")
      val result = field[String](request, "op") match {
        case "params"      => params()
        case "read"        => read(request)
        case "group"       => attempt(group(request))
        case "parse"       => attempt(parseObject(request))
        case "script"      => attempt(script(request))
        case "evaluate"    => attempt(evaluate(request))
        case "transaction" => attempt(transaction(request))
        case "blocks"      => blocks(request)
        case "headers"     => headers(request)
        case "field"       => fieldArithmetic(request)
        case "proof"       => attempt(proof(request))
        case "hash"        => hash(request)
        case "merkle"      => merkle(request)
        case "merkleProof" => attempt(merkleProof(request))
        case "sections"    => sections(request)
        case "methods"     => methods(request)
        case "pow"         => attempt(pow(request))
        case "tableSize"   => tableSize(request)
        case "nBits"       => nBits(request)
        case "difficulty"  => attempt(difficulty(request))
        case "contracts"   => contracts(request)
        case "address"     => attempt(address(request))
        case "avlProve"    => avlProve(request)
        case "avlVerify"   => attempt(avlVerify(request))
        case "launch"      => launch(request)
        case "parameters"  => attempt(parameters(request))
        case "voting"      => attempt(voting(request))
        case op            => throw new IllegalArgumentException(s"$name: unknown op $op")
      }
      responses.println(result.deepMerge(Json.obj("name" -> name.asJson)).noSpaces)
    }

  // The node logs to stdout, which carries the responses.
  private def silenceLogs(): Unit =
    LoggerFactory.getLogger(org.slf4j.Logger.ROOT_LOGGER_NAME).asInstanceOf[Logger].setLevel(Level.OFF)

  // ---- operations

  private def params(): Json = {
    val perNetwork = networks.map { network =>
      val cfg = config(network)
      def raw(path: String): Json =
        orThrow(parse(cfg.getConfig(path).root().render(ConfigRenderOptions.concise())))
      network -> Json.obj(
        "chain" -> raw("ergo.chain"),
        "blockIntervalMillis" -> cfg.getDuration("ergo.chain.blockInterval").toMillis.asJson,
        "magicBytes" -> cfg.getIntList("scorex.network.magicBytes").asScala.map(_.toInt).asJson,
        "p2pAddress" -> cfg.getString("scorex.network.bindAddress").asJson,
        "knownPeers" -> cfg.getStringList("scorex.network.knownPeers").asScala.asJson,
        "apiAddress" -> cfg.getString("scorex.restApi.bindAddress").asJson,
        "checkpoint" -> (if (cfg.hasPath("ergo.node.checkpoint")) raw("ergo.node.checkpoint") else Json.Null)
      )
    }
    Json.obj(
      "referenceVersion" -> Version.VersionString.asJson,
      "ruleActivationHeights" -> Json.obj(
        "dataInputsUnique" -> ErgoTransaction.DataInputsUniquenessHeight.asJson,
        "rentDistinctOutputs" -> ValidationRules.StorageRentDistinctOutputsActivationHeight.asJson
      ),
      "networks" -> Json.obj(perNetwork: _*)
    )
  }

  /** Reads primitives in the order of "as", up to the first failure, and writes each one again. */
  private def read(request: Json): Json = {
    val reader = SigmaSerializer.startReader(hex(field[String](request, "bytes")))
    orThrow(request.hcursor.get[Option[Int]]("limit")).foreach(reader.positionLimit = _)
    val writer = new VLQByteBufferWriter(new ByteArrayBuilder())

    def readOne(kind: String): Json = kind.split(':') match {
      case Array("byte")   => val x = reader.getUByte(); writer.putUByte(x); x.asJson
      case Array("peek")   => (reader.peekByte() & 0xFF).asJson
      case Array("int16")  => val x = reader.getShort(); writer.putShort(x); x.asJson
      case Array("uint16") => val x = reader.getUShort(); writer.putUShort(x); x.asJson
      case Array("int32")  => val x = reader.getInt(); writer.putInt(x); x.asJson
      case Array("uint32") => val x = reader.getUInt(); writer.putUInt(x); x.asJson
      case Array("uint31") => val x = reader.getUIntExact; writer.putUInt(x.toLong); x.asJson
      case Array("int64")  => val x = reader.getLong(); writer.putLong(x); x.asJson
      case Array("uint64") =>
        val x = reader.getULong()
        writer.putULong(x)
        Json.fromBigInt(BigInt(java.lang.Long.toUnsignedString(x)))
      case Array("option") =>
        val x = reader.getOption(())
        writer.putOption(x)((_, _) => ())
        x.isDefined.asJson
      case Array("bytes", n)     => val x = reader.getBytes(n.toInt); writer.putBytes(x); Algos.encode(x).asJson
      case Array("bytesUpTo", n) => val x = reader.getBytesUnsafe(n.toInt); writer.putBytes(x); Algos.encode(x).asJson
      case Array("bits", n)      => val x = reader.getBits(n.toInt); writer.putBits(x); x.asJson
      case _                     => throw new BadRequest(s"unknown primitive $kind")
    }

    var values = Vector.empty[Json]
    val outcome = attempt {
      field[Seq[String]](request, "as").foreach(kind => values :+= readOne(kind))
      Json.obj("remaining" -> reader.remaining.asJson)
    }
    Json.obj("values" -> values.asJson, "written" -> Algos.encode(writer.toBytes).asJson).deepMerge(outcome)
  }

  /** Decodes "points", applies "function" to them and encodes the result. */
  private def group(request: Json): Json = {
    val points = field[Seq[String]](request, "points")
      .map(p => GroupElementSerializer.parse(SigmaSerializer.startReader(hex(p))))
    val result = (field[String](request, "function"), points) match {
      case ("decode", Seq(p))      => p
      case ("negate", Seq(p))      => CryptoFacade.negatePoint(p)
      case ("multiply", Seq(p, q)) => CryptoFacade.multiplyPoints(p, q)
      case ("exponentiate", Seq(p)) =>
        CryptoFacade.exponentiatePoint(p, new BigInteger(field[String](request, "exponent")))
      case (function, _) => throw new BadRequest(s"cannot apply $function to ${points.size} points")
    }
    Json.obj("point" -> Algos.encode(GroupElementSerializer.toBytes(result)).asJson)
  }

  private def hash(request: Json): Json = {
    val bytes = hex(field[String](request, "bytes"))
    Json.obj(
      "blake2b256" -> Algos.encode(Algos.hash(bytes)).asJson,
      "sha256" -> Algos.encode(Sha256(bytes)).asJson
    )
  }

  /** The root of a tree over "leaves", a proof of each leaf, and one batch proof for "indices". */
  private def merkle(request: Json): Json = {
    val leaves = field[Seq[String]](request, "leaves").map(l => LeafData @@ hex(l))
    val tree = Algos.merkleTree(leaves)
    val batch = tree.proofByIndices(field[Seq[Int]](request, "indices"))
    Json.obj(
      "root" -> Algos.encode(Algos.merkleTreeRoot(leaves)).asJson,
      "proofs" -> leaves.indices.map(i => tree.proofByIndex(i).map(_.asJson)).asJson,
      "batch" -> batch.map(b => Algos.encode(batchProofs.serialize(b))).asJson
    )
  }

  private val batchProofs = new BatchMerkleProofSerializer[Digest32, CryptographicHash[Digest32]]()(Algos.hash)

  /** Reads a batch proof and checks it against "root". */
  private def merkleProof(request: Json): Json = {
    val proof = batchProofs.deserialize(hex(field[String](request, "batch"))).get
    val root = Digest32 @@ hex(field[String](request, "root"))
    Json.obj("written" -> Algos.encode(batchProofs.serialize(proof)).asJson)
      .deepMerge(attempt(Json.obj("valid" -> proof.valid(root).asJson)))
  }

  /**
    * The binary sections of a block and the leaves of its transaction tree. Every section must match
    * the header. Nodes do not serve the AD proofs of block 1, so they are made here.
    */
  private def sections(request: Json): Json = {
    val network = field[String](request, "network")
    val given = orThrow(field[Json](request, "block").as[ErgoFullBlock])
    val block = if (given.height == 1 && given.adProofs.isEmpty) {
      given.copy(adProofs = Some(genesisProofs(network, given)))
    } else given
    val proofs = block.adProofs.getOrElse(throw new BadRequest(s"block ${block.id} has no AD proofs"))
    block.toSeq.tail.foreach {
      case s if block.header.sectionIds.exists(_._2 == s.id) =>
      case s => throw new BadRequest(s"section ${s.id} does not match header ${block.id}")
    }
    Json.obj(
      "id" -> block.id.asJson,
      "height" -> block.height.asJson,
      "version" -> block.header.version.toInt.asJson,
      "transactionsRoot" -> Algos.encode(block.header.transactionsRoot).asJson,
      "extensionRoot" -> Algos.encode(block.header.extensionRoot).asJson,
      "adProofsRoot" -> Algos.encode(block.header.ADProofsRoot).asJson,
      "transactionIds" -> block.blockTransactions.txIds.map(Algos.encode(_)).asJson,
      "witnessIds" -> block.blockTransactions.witnessIds.map(Algos.encode(_)).asJson,
      "extensionFields" -> block.extension.fields
        .map { case (k, v) => Seq(Algos.encode(k), Algos.encode(v)) }.asJson,
      "header" -> encode(HeaderSerializer, block.header).asJson,
      "blockTransactions" -> encode(BlockTransactionsSerializer, block.blockTransactions).asJson,
      "extension" -> encode(ExtensionSerializer, block.extension).asJson,
      "adProofs" -> encode(ADProofsSerializer, proofs).asJson,
      // Newest first.
      "parents" -> field[Seq[Json]](request, "parents")
        .map(h => encode(HeaderSerializer, orThrow(h.as[Header]))).asJson,
      // Absent before the first voting epoch.
      "epochExtension" -> field[Option[Json]](request, "epochExtension")
        .map(e => encode(ExtensionSerializer, orThrow(e.as[Extension]))).asJson
    )
  }

  private def genesisProofs(network: String, block: ErgoFullBlock): ADProofs = {
    val node = settings(network, Files.createTempDirectory("oracle"))
    val state = ErgoState.generateGenesisUtxoState(ErgoState.stateDir(node), node)._1
    try {
      ADProofs(block.id, state.proofsForTransactions(block.transactions).get._1)
    } finally state.closeStorage()
  }

  private def parseObject(request: Json): Json = {
    val bytes = hex(field[String](request, "bytes"))

    // Without a script version the node's default applies.
    def versioned(block: => Json): Json =
      if (request.hcursor.downField("scriptVersion").succeeded) withScriptVersion(request)(block) else block

    def section[T](serializer: ReferenceSerializer[T])(id: T => String): Json = {
      val reader = new VLQByteBufferReader(ByteBuffer.wrap(bytes))
      val value = serializer.parse(reader)
      parsed(Some(id(value)), encode(serializer, value), reader.remaining)
    }

    field[String](request, "type") match {
      case "transaction" =>
        versioned {
          var witnessId = ""
          section(ErgoTransactionSerializer) { t =>
            witnessId = Algos.encode(t.witnessSerializedId)
            t.id
          }.deepMerge(Json.obj("witnessId" -> witnessId.asJson))
        }
      case "header"            => section(HeaderSerializer)(h => h.id)
      case "blockTransactions" => section(BlockTransactionsSerializer)(s => s.id)
      case "extension"         => section(ExtensionSerializer)(s => s.id)
      case "adProofs"          => section(ADProofsSerializer)(s => s.id)
      case "box"               => versioned(section(ErgoBoxSerializer)(b => Algos.encode(b.id)))
      case "ergoTree" =>
        withScriptVersion(request) {
          val reader = SigmaSerializer.startReader(bytes)
          val tree = ErgoTreeSerializer.DefaultSerializer.deserializeErgoTree(reader, SigmaSerializer.MaxPropositionSize)
          // An unparseable sized tree is kept as raw bytes, which is a success for the node.
          parsed(None, Algos.encode(ErgoTreeSerializer.DefaultSerializer.serializeErgoTree(tree)), reader.remaining)
            .deepMerge(Json.obj("unparsed" -> tree.root.isLeft.asJson))
        }
      case "type" =>
        withScriptVersion(request) {
          val reader = SigmaSerializer.startReader(bytes)
          val tpe = reader.getType()
          parsed(None, encodeType(tpe), reader.remaining)
        }
      case "constant" =>
        withScriptVersion(request) {
          val reader = SigmaSerializer.startReader(bytes)
          val serializer = ConstantSerializer(DeserializationSigmaBuilder)
          val constant = serializer.deserialize(reader)
          val writer = SigmaSerializer.startWriter()
          serializer.serialize(constant, writer)
          parsed(None, Algos.encode(writer.toBytes), reader.remaining)
        }
      case "value" =>
        withScriptVersion(request) {
          val reader = SigmaSerializer.startReader(bytes)
          val value = ValueSerializer.deserialize(reader)
          parsed(None, Algos.encode(ValueSerializer.serialize(value)), reader.remaining)
        }
      case other => throw new IllegalArgumentException(s"unknown type $other")
    }
  }

  private def parsed(id: Option[String], bytes: String, remaining: Int): Json = {
    val fields = id.map("id" -> _.asJson).toSeq ++
      Seq("bytes" -> bytes.asJson, "remaining" -> remaining.asJson)
    Json.obj(fields: _*)
  }

  // "scriptVersion" is the activated script version, which is the block version minus one.
  // "treeVersion" is the version of the script being read, which is the activated one by default.
  private def withScriptVersion(request: Json)(block: => Json): Json = {
    val version = field[Int](request, "scriptVersion").toByte
    val treeVersion = orThrow(request.hcursor.get[Option[Int]]("treeVersion")).fold(version)(_.toByte)
    VersionContext.withVersions(version, treeVersion)(block)
  }

  private def encodeType(tpe: SType): String = {
    val writer = SigmaSerializer.startWriter()
    writer.putType(tpe)
    Algos.encode(writer.toBytes)
  }

  /** Lists the methods of every type that scripts of a version can call. */
  private def methods(request: Json): Json = withScriptVersion(request) {
    val containers = (0 to 127).map(_.toByte).filter(id => MethodsContainer.contains(id)).map(id => MethodsContainer(id))
    val found = for {
      container <- containers
      method <- (0 to 127).flatMap(id => container.getMethodById(id.toByte))
    } yield (container, method)
    // Function types can only be written in the newest version.
    val signatures = VersionContext.withVersions(3, 3)(found.map { case (_, method) => encodeType(method.stype) })
    val listed = found.zip(signatures).map { case ((container, method), signature) =>
      Json.obj(
        "type" -> container.typeId.toInt.asJson,
        "id" -> method.methodId.toInt.asJson,
        "name" -> method.name.asJson,
        "signature" -> signature.asJson,
        "explicitTypeArgs" -> method.explicitTypeArgs.map(_.name).asJson)
    }
    Json.obj("types" -> containers.map(_.typeId.toInt).asJson, "methods" -> listed.asJson)
  }

  // Every network uses the same table size and number of elements.
  private lazy val scheme = chain("mainnet").powScheme

  private def chain(network: String) = settings(network, Path.of("/nonexistent")).chainSettings

  private def treeOperations(request: Json): Seq[Operation] =
    field[Seq[(String, String, String)]](request, "operations").map { case (kind, keyHex, argument) =>
      val key = ADKey @@ hex(keyHex)
      def value = ADValue @@ hex(argument)
      kind match {
        case "lookup"         => Lookup(key)
        case "insert"         => Insert(key, value)
        case "update"         => Update(key, value)
        case "insertOrUpdate" => InsertOrUpdate(key, value)
        case "remove"         => Remove(key)
        case "removeIfExists" => RemoveIfExists(key)
        case "add"            => UpdateLongBy(key, argument.toLong)
        case other            => throw new BadRequest(s"unknown operation $other")
      }
    }

  /** The old value, null if there was none, or false if the operation failed. */
  private def operationResult(result: Try[Option[ADValue]]): Json = result match {
    case Success(Some(value)) => Algos.encode(value).asJson
    case Success(None)        => Json.Null
    case Failure(_)           => false.asJson
  }

  /** Runs operations on a new tree and proves them in batches. */
  private def avlProve(request: Json): Json = {
    val prover = new BatchAVLProver[Digest32, Blake2b256.type](
      field[Int](request, "keyLength"), field[Option[Int]](request, "valueLength"))
    val ends = field[Set[Int]](request, "proveAfter")
    val batches = Seq.newBuilder[Json]
    val results = treeOperations(request).zipWithIndex.map { case (operation, i) =>
      val result = operationResult(prover.performOneOperation(operation))
      if (ends(i)) {
        batches += Json.obj(
          "proof" -> Algos.encode(prover.generateProof()).asJson, "digest" -> Algos.encode(prover.digest).asJson)
      }
      result
    }
    Json.obj("results" -> results.asJson, "batches" -> batches.result().asJson)
  }

  /** Runs operations on the tree in a proof. */
  private def avlVerify(request: Json): Json = {
    val verifier = new BatchAVLVerifier[Digest32, Blake2b256.type](
      ADDigest @@ hex(field[String](request, "digest")), SerializedAdProof @@ hex(field[String](request, "proof")),
      field[Int](request, "keyLength"), field[Option[Int]](request, "valueLength"),
      field[Option[Int]](request, "maxOperations"), field[Option[Int]](request, "maxRemovals")) {
      override protected def logError(t: Throwable): Unit = ()
    }
    val accepted = verifier.digest.isDefined
    val results = treeOperations(request).map(o => operationResult(verifier.performOneOperation(o)))
    Json.obj(
      "accepted" -> accepted.asJson,
      "results" -> results.asJson,
      "digest" -> verifier.digest.map(Algos.encode(_)).asJson
    )
  }

  private def rulesJson(u: ErgoValidationSettingsUpdate): Json =
    encode(ErgoValidationSettingsUpdateSerializer, u).asJson

  private def tableJson(p: Parameters): Json =
    p.parametersTable.toSeq.sortBy(_._1).map { case (k, v) => Seq(k.toInt, v) }.asJson

  /** What miners vote on, before the first block. */
  private def launch(request: Json): Json = {
    val p = settings(field[String](request, "network"), Path.of("/nonexistent")).launchParameters
    val initial = ErgoValidationSettings.initial
    Json.obj(
      "height" -> p.height.asJson,
      "table" -> tableJson(p),
      "proposed" -> rulesJson(p.proposedUpdate),
      "mandatoryRules" -> initial.rules.filterNot(_._2.mayBeDisabled).keys.toSeq.sorted.asJson,
      "optionalRules" -> initial.rules.filter(_._2.mayBeDisabled).keys.toSeq.sorted.asJson,
      "scriptRules" -> initial.sigmaSettings.map(_._1).toSeq.sorted.asJson
    )
  }

  private def ruleUpdate(request: Json, name: String) =
    ErgoValidationSettingsUpdateSerializer.parseBytes(hex(field[String](request, name)))

  private def table(request: Json) =
    field[Seq[(Int, Int)]](request, "table").map { case (k, v) => k.toByte -> v }.toMap

  private def voteCounts(request: Json) =
    field[Seq[(Int, Int)]](request, "votes").map { case (k, n) => k.toByte -> n }.toArray

  /** Computes the parameters of a new epoch from the votes of the one before. */
  private def parameters(request: Json): Json = {
    val (next, activated) = Parameters(0, table(request), ErgoValidationSettingsUpdate.empty).update(
      field[Int](request, "height"), field[Boolean](request, "forkVote"), voteCounts(request),
      ruleUpdate(request, "proposed"), chain(field[String](request, "network")).voting)
    Json.obj("table" -> tableJson(next), "activated" -> rulesJson(activated))
  }

  /** Applies the votes of a header, and at the start of an epoch its extension, to a voting state. */
  private def voting(request: Json): Json = {
    val chainSettings = chain(field[String](request, "network"))
    val before = new ErgoStateContext(Seq.empty, None, chainSettings.genesisStateDigest,
      Parameters(field[Int](request, "epochHeight"), table(request), ruleUpdate(request, "proposed")),
      ErgoValidationSettings.initial.updated(ruleUpdate(request, "rules")),
      VotingData(voteCounts(request)))(chainSettings)
    val header = HeaderSerializer.parse(new VLQByteBufferReader(ByteBuffer.wrap(hex(field[String](request, "header")))))
    val extension = field[Option[Seq[(String, String)]]](request, "extension")
      .map(fields => Extension(header.id, fields.map { case (k, v) => hex(k) -> hex(v) }))
    val check = classOf[ErgoStateContext].getDeclaredMethods.find(_.getName.endsWith("validateVotes")).get
    check.setAccessible(true)
    val after = check.invoke(before, header).asInstanceOf[ValidationState[ErgoStateContext]].result.toTry
      .flatMap(_ => before.process(header, extension)).get
    Json.obj(
      "epochHeight" -> after.currentParameters.height.asJson,
      "table" -> tableJson(after.currentParameters),
      "proposed" -> rulesJson(after.currentParameters.proposedUpdate),
      "rules" -> rulesJson(after.validationSettings.updateFromInitial),
      "votes" -> after.votingData.epochVotes.toSeq.map { case (k, n) => Seq(k.toInt, n) }.asJson
    )
  }

  /** Checks the proof of work of a header and shows how it is derived. */
  private def pow(request: Json): Json = {
    val header = HeaderSerializer.parse(new VLQByteBufferReader(ByteBuffer.wrap(hex(field[String](request, "header")))))
    val message = scheme.msgByHeader(header)
    val size = scheme.calcN(header)
    val nonce = header.powSolution.n
    val height = Ints.toByteArray(header.height)
    val seed = if (header.version == 1) {
      message ++ nonce
    } else {
      val i = BigInt(1, Algos.hash(message ++ nonce).takeRight(8)).mod(size)
      Algos.hash(Ints.toByteArray(i.toInt) ++ height ++ scheme.M).drop(1) ++ message ++ nonce
    }
    val indexes = hidden("genIndexes")(seed, Int.box(size)).asInstanceOf[Seq[Int]]
    val elements = indexes.map { index =>
      val lazyHeight: () => Array[Byte] = () => height
      hidden("genElement")(Byte.box(if (header.version == 1) 1 else 2), message,
        groupElemToBytes(header.powSolution.pk), groupElemToBytes(header.powSolution.w),
        Ints.toByteArray(index), lazyHeight).asInstanceOf[BigInt].toString
    }
    Json.obj(
      "message" -> Algos.encode(message).asJson,
      "version" -> header.version.toInt.asJson,
      "height" -> header.height.asJson,
      "publicKey" -> Algos.encode(groupElemToBytes(header.powSolution.pk)).asJson,
      "oneTimeKey" -> Algos.encode(groupElemToBytes(header.powSolution.w)).asJson,
      "nonce" -> Algos.encode(nonce).asJson,
      "seed" -> Algos.encode(seed).asJson,
      "tableSize" -> size.asJson,
      "indexes" -> indexes.asJson,
      "elements" -> elements.asJson,
      "hit" -> scheme.powHit(header).toString.asJson,
      "valid" -> scheme.validate(header).isSuccess.asJson
    )
  }

  private def hidden(name: String)(args: AnyRef*): AnyRef = {
    val method = classOf[AutolykosPowScheme].getDeclaredMethods.find(_.getName.endsWith(name)).get
    method.setAccessible(true)
    method.invoke(scheme, args: _*)
  }

  private def tableSize(request: Json): Json = {
    val version = field[Int](request, "version").toByte
    Json.obj("sizes" -> field[Seq[Int]](request, "heights").map(scheme.calcN(version, _)).asJson)
  }

  /** Decodes compact difficulties and encodes full ones. */
  private def nBits(request: Json): Json = Json.obj(
    "decoded" -> field[Seq[Long]](request, "decode").map(DifficultySerializer.decodeCompactBits(_).toString).asJson,
    "encoded" -> field[Seq[String]](request, "encode")
      .map(d => Algos.encode(DifficultySerializer.uint32ToByteArrayBE(DifficultySerializer.encodeCompactBits(BigInt(d))))).asJson
  )

  /** Calculates a difficulty from the last headers of earlier epochs, oldest first. */
  private def difficulty(request: Json): Json = {
    val adjustment = new DifficultyAdjustment(chain(field[String](request, "network")))
    val epochLength = field[Int](request, "epochLength")
    val headers = field[Seq[(Int, Long, Long)]](request, "headers").map((header _).tupled)
    val result = field[String](request, "algorithm") match {
      case "original" => adjustment.calculate(headers, epochLength)
      case "eip37"    => adjustment.eip37Calculate(headers, epochLength)
      case other      => throw new BadRequest(s"unknown algorithm $other")
    }
    Json.obj("difficulty" -> result.toString.asJson)
  }

  private def header(height: Int, timestamp: Long, nBits: Long): Header = {
    val zeros = Digest32 @@ new Array[Byte](32)
    val solution = new AutolykosSolution(AutolykosSolution.pkForV2, AutolykosSolution.wForV2, new Array[Byte](8), 0)
    Header(2, Header.GenesisParentId, zeros, ADDigest @@ new Array[Byte](33), zeros, timestamp, nBits, height, zeros,
      solution, new Array[Byte](3), Array.emptyByteArray)
  }

  /** The scripts that the protocol itself uses. */
  private def contracts(request: Json): Json = {
    val settings = chain(field[String](request, "network"))
    val rules = settings.reemission.reemissionRules
    Json.obj(
      "fee" -> tree(settings.monetary.feeProposition),
      "foundation" -> tree(ErgoTreePredef.foundationScript(settings.monetary)),
      "genesis" -> ErgoState.genesisBoxes(settings).map(b => encode(ErgoBoxSerializer, b)).asJson,
      "emission" -> tree(ErgoTreePredef.emissionBoxProp(settings.monetary)),
      "payToReemission" -> tree(rules.payToReemission),
      "reemission" -> tree(rules.reemissionBoxProp(settings.monetary))
    )
  }

  private def tree(value: ErgoTree): Json =
    Algos.encode(ErgoTreeSerializer.DefaultSerializer.serializeErgoTree(value)).asJson

  /** Converts "tree" to an address, or "address" to a tree. */
  private def address(request: Json): Json = {
    val encoder = ErgoAddressEncoder(chain(field[String](request, "network")).addressPrefix)
    val result = field[Option[String]](request, "tree") match {
      case Some(bytes) =>
        encoder.fromProposition(ErgoTreeSerializer.DefaultSerializer.deserializeErgoTree(hex(bytes))).get
      case None => encoder.fromString(field[String](request, "address")).get
    }
    Json.obj(
      "address" -> encoder.toString(result).asJson,
      "type" -> result.addressTypePrefix.toInt.asJson,
      "content" -> Algos.encode(result.contentBytes).asJson,
      "tree" -> tree(result.script)
    )
  }

  /** Reduces and verifies the script of one input, starting from zero cost. */
  private def script(request: Json): Json = {
    val spend = Spend(request)
    val index = field[Int](request, "input")
    val input = spend.tx.inputs(index)
    val proof = input.spendingProof
    val context = new ErgoContext(
      spend.context,
      TransactionContext(spend.inputs, spend.dataInputs, spend.tx),
      InputContext(index.toShort, proof.extension),
      costLimit = spend.context.currentParameters.maxBlockCost.toLong,
      initCost = 0
    )
    val interpreter = ErgoInterpreter(spend.context.currentParameters)
    val tree = spend.inputs(index).ergoTree
    val (verified, cost) = interpreter.verify(tree, context, proof, spend.tx.messageToSign).get
    // The node accepts storage rent claims and scripts of a future version without reducing them, so
    // a failed reduction is not a failed verification.
    val reduction = Try(interpreter.fullReduction(tree, context)).toOption.fold(Json.obj()) { reduced =>
      Json.obj(
        "proposition" -> Algos.encode(SigmaBoolean.serializer.toBytes(reduced.value)).asJson,
        "reductionCost" -> reduced.cost.asJson
      )
    }
    reduction.deepMerge(Json.obj("verified" -> verified.asJson, "cost" -> cost.asJson))
  }

  /**
    * Evaluates a script of any type. Without "inputs", the context spends a box that holds the script
    * and the values in "registers", and everything that the request leaves out is empty or zero.
    */
  private def evaluate(request: Json): Json = {
    val activated = field[Int](request, "scriptVersion").toByte
    val bytes = hex(field[String](request, "tree"))
    val tree = anyTree(bytes)
    def optional[T: Decoder](name: String): Option[T] = orThrow(request.hcursor.get[Option[T]](name))
    def value(encoded: String): EvaluatedValue[_ <: SType] =
      VersionContext.withVersions(activated, activated) {
        SigmaSerializer.startReader(hex(encoded)).getValue().asInstanceOf[EvaluatedValue[_ <: SType]]
      }
    def extension(values: Map[String, String]): ContextExtension =
      ContextExtension(values.map { case (id, encoded) => id.toInt.toByte -> value(encoded) })
    def boxes(name: String): Option[IndexedSeq[ErgoBox]] = optional[Seq[String]](name)
      .map(_.map(box => ErgoBox.sigmaSerializer.parse(SigmaSerializer.startReader(hex(box)))).toIndexedSeq)

    lazy val spent = {
      // A node keeps a script that it cannot use as bytes.
      val held = Try(ErgoTreeSerializer.DefaultSerializer.deserializeErgoTree(bytes)).toOption
        .filter(_.root.isLeft).getOrElse(tree)
      val registers = optional[Seq[String]]("registers").getOrElse(Nil).zipWithIndex
        .map { case (encoded, i) => ErgoBox.nonMandatoryRegisters(i) -> value(encoded) }
      new ErgoBox(1000000L, held, Colls.emptyColl, registers.toMap, scorex.util.bytesToId(new Array[Byte](32)), 0, 0)
    }
    val headers = optional[Seq[String]]("headers").getOrElse(Nil)
      .map(h => ErgoHeader.sigmaSerializer.parse(SigmaSerializer.startReader(hex(h))))
    val preHeader = optional[Json]("preHeader").fold(
      CPreHeader(
        (activated + 1).toByte, Colls.fromArray(new Array[Byte](32)), 3L, 0L, 0,
        CGroupElement(sigma.crypto.CryptoConstants.dlogGroup.generator),
        Colls.fromArray(new Array[Byte](3)))
    ) { p =>
      CPreHeader(
        field[Int](p, "version").toByte, Colls.fromArray(hex(field[String](p, "parentId"))),
        field[Long](p, "timestamp"), field[Long](p, "nBits"), field[Int](p, "height"),
        CGroupElement(GroupElementSerializer.parse(SigmaSerializer.startReader(hex(field[String](p, "minerPk"))))),
        Colls.fromArray(hex(field[String](p, "votes"))))
    }
    val inputs = boxes("inputs").getOrElse(IndexedSeq(spent))
    val dataInputs = boxes("dataInputs").getOrElse(IndexedSeq.empty)
    val extensions = optional[Seq[Map[String, String]]]("extensions").getOrElse(Nil).map(extension)
    val self = optional[Int]("self").getOrElse(0)
    val context = new ErgoLikeContext(
      lastBlockUtxoRoot = headers.headOption.fold(AvlTreeData.dummy) { h =>
        AvlTreeData.dummy.copy(digest = Colls.fromArray(h.stateRoot))
      },
      headers = Colls.fromArray(headers.map(h => new CHeader(h): sigma.Header).toArray),
      preHeader = preHeader,
      dataBoxes = dataInputs,
      boxesToSpend = inputs,
      spendingTransaction = new ErgoLikeTransaction(
        // SANTA gives variables to more inputs than there are boxes.
        inputs.indices.union(extensions.indices).distinct.map { i =>
          Input(inputs(math.min(i, inputs.length - 1)).id,
            new ProverResult(Array.emptyByteArray, extensions.lift(i).getOrElse(ContextExtension.empty)))
        },
        dataInputs.map(b => DataInput(b.id)),
        boxes("outputs").getOrElse(IndexedSeq.empty)),
      selfIndex = self,
      extension = optional[Map[String, String]]("extension").map(extension)
        .orElse(extensions.lift(self)).getOrElse(ContextExtension.empty),
      validationSettings = org.ergoplatform.validation.ValidationRules.currentSettings,
      costLimit = optional[Long]("costLimit").getOrElse(1000000L),
      initCost = 0L,
      activatedScriptVersion = activated
    ).withErgoTreeVersion(tree.version)

    VersionContext.withVersions(activated, tree.version) {
      val cost = new CostAccumulator(JitCost(0), Some(JitCost.fromBlockCost(Math.toIntExact(context.costLimit))))
      val inline = tree.isConstantSegregation && tree.hasDeserialize
      val (result, _) = try CErgoTreeEvaluator.eval(
        context.toSigmaContext(), cost, tree.constants, tree.toProposition(replaceConstants = inline),
        CErgoTreeEvaluator.DefaultEvalSettings)
      catch { case e: StackOverflowError => throw new IllegalStateException("stack overflow", e) }
      Json.obj("value" -> encodeValue(result), "cost" -> cost.totalCost.value.asJson)
    }
  }

  /** Reads a script whose result can have any type, which the node only allows in its own tests. */
  private def anyTree(bytes: Array[Byte]): ErgoTree = {
    val read = ErgoTreeSerializer.DefaultSerializer.getClass.getMethods
      .find(m => m.getName == "deserializeErgoTree" && m.getParameterCount == 3).get
    try read.invoke(ErgoTreeSerializer.DefaultSerializer, SigmaSerializer.startReader(bytes),
      Int.box(SigmaSerializer.MaxPropositionSize), Boolean.box(false)).asInstanceOf[ErgoTree]
    catch { case e: java.lang.reflect.InvocationTargetException => throw e.getCause }
  }

  /** Encodes the result of a script as the SANTA suite does. */
  private def encodeValue(value: Any): Json = {
    def scalar(kind: String, v: Json): Json = Json.obj("kind" -> kind.asJson, "value" -> v)
    def bytes(kind: String, key: String, v: Array[Byte]): Json =
      Json.obj("kind" -> kind.asJson, key -> Algos.encode(v).asJson)
    value match {
      case v: Boolean         => scalar("Boolean", v.asJson)
      case v: Byte            => scalar("Byte", v.toInt.asJson)
      case v: Short           => scalar("Short", v.toInt.asJson)
      case v: Int             => scalar("Int", v.asJson)
      case v: Long            => scalar("Long", v.toString.asJson)
      case v: CBigInt         => scalar("BigInt", v.wrappedValue.toString.asJson)
      case v: CUnsignedBigInt => scalar("UnsignedBigInt", v.wrappedValue.toString.asJson)
      case v: CGroupElement   => bytes("GroupElement", "bytes_hex", v.getEncoded.toArray)
      case v: CSigmaProp      => bytes("SigmaProp", "raw_hex", SigmaBoolean.serializer.toBytes(v.sigmaTree))
      case v: CBox            => bytes("Box", "bytes_hex", v.ebox.bytes)
      case v: CHeader         => bytes("Header", "bytes_hex", v.ergoHeader.bytes)
      case v: CAvlTree        => bytes("AvlTree", "bytes_hex", AvlTreeData.serializer.toBytes(v.treeData))
      case v: Coll[_] =>
        Json.obj(
          "kind" -> "Coll".asJson,
          "elem" -> encodeTypeName(Evaluation.rtypeToSType(v.tItem)),
          "items" -> v.toArray.toSeq.map(encodeValue).asJson)
      case (a, b)    => Json.obj("kind" -> "Tuple".asJson, "items" -> Seq(encodeValue(a), encodeValue(b)).asJson)
      case v: Option[_] => scalar("Option", v.fold(Json.Null)(encodeValue))
      case v         => Json.obj("kind" -> "Opaque".asJson)
    }
  }

  private def encodeTypeName(tpe: SType): Json = tpe match {
    case t: STuple         => Json.obj("tag" -> "STuple".asJson, "items" -> t.items.map(encodeTypeName).asJson)
    case t: SCollection[_] => Json.obj("tag" -> "SColl".asJson, "elem" -> encodeTypeName(t.elemType))
    case t: SOption[_]     => Json.obj("tag" -> "SOption".asJson, "elem" -> encodeTypeName(t.elemType))
    case t                 => Json.obj("tag" -> ("S" + t.toString.stripPrefix("S").stripSuffix("$")).asJson)
  }

  private def transaction(request: Json): Json = {
    val spend = Spend(request)
    val encoded = Json.obj(
      "id" -> spend.tx.id.asJson,
      "transaction" -> encode(ErgoTransactionSerializer, spend.tx).asJson,
      "inputs" -> spend.inputs.map(encode(ErgoBoxSerializer, _)).asJson,
      "dataInputs" -> spend.dataInputs.map(encode(ErgoBoxSerializer, _)).asJson,
      "headers" -> spend.context.lastHeaders.map(encode(HeaderSerializer, _)).asJson,
      "epochExtension" -> encode(ExtensionSerializer, spend.epoch).asJson
    )
    encoded.deepMerge(attempt {
      spend.tx.statelessValidity().get
      val verifier = ErgoInterpreter(spend.context.currentParameters)
      val cost = spend.tx
        .validateStateful(spend.inputs, spend.dataInputs, spend.context, 0L)(verifier)
        .result.toTry.get
      Json.obj("cost" -> cost.asJson)
    })
  }

  /**
    * Applies blocks from genesis to an empty node: header and section checks through its history,
    * then transactions through its UTXO state. Stops at the first block it rejects.
    */
  private def blocks(request: Json): Json = {
    val dir = Files.createTempDirectory("oracle")
    val node = settings(field[String](request, "network"), dir)
    val history = ErgoHistory.readOrGenerate(node)(null)
    var state: UtxoState = ErgoState.generateGenesisUtxoState(ErgoState.stateDir(node), node)._1
    val genesis = Algos.encode(state.rootDigest)

    def applyBlock(block: ErgoFullBlock): Json = {
      def append(section: BlockSection): Unit = history.append(section).get
      append(block.header)
      append(block.blockTransactions)
      append(block.extension)
      val context = state.stateContext.appendFullBlock(block).get
      val created = block.transactions.flatMap(_.outputs).map(b => Algos.encode(b.id) -> b).toMap
      val cost = ErgoState.execTransactions(block.transactions, context, node.nodeSettings) { id =>
        created.get(Algos.encode(id)).orElse(state.boxById(id))
          .fold[Try[ErgoBox]](Failure(new NoSuchElementException(Algos.encode(id))))(Success(_))
      }.toTry.get
      state = state.applyModifier(block, None)(_ => ()).get
      history.reportModifierIsValid(block).get
      Json.obj("stateDigest" -> Algos.encode(state.rootDigest).asJson, "cost" -> cost.asJson)
    }

    try {
      val results = field[Seq[Json]](request, "blocks").toStream.map { json =>
        attempt {
          val block = orThrow(json.as[ErgoFullBlock])
          val sections = Json.obj(
            "id" -> block.id.asJson,
            "height" -> block.height.asJson,
            "header" -> encode(HeaderSerializer, block.header).asJson,
            "blockTransactions" -> encode(BlockTransactionsSerializer, block.blockTransactions).asJson,
            "extension" -> encode(ExtensionSerializer, block.extension).asJson
          )
          sections.deepMerge(attempt(applyBlock(block)))
        }
      }
      val (accepted, rest) = results.span(_.hcursor.downField("error").failed)
      Json.obj("genesisStateDigest" -> genesis.asJson, "blocks" -> (accepted ++ rest.take(1)).toList.asJson)
    } finally {
      history.closeStorage()
      state.closeStorage()
    }
  }

  /**
    * Adds headers to an empty history, or reports known ones as invalid, and describes the best
    * chain after each step.
    */
  private def headers(request: Json): Json = {
    val dir = Files.createTempDirectory("oracle")
    val network = settings(field[String](request, "network"), dir)
    val checkpoint = request.hcursor.get[Json]("checkpoint").toOption.map { c =>
      CheckpointSettings(field[Int](c, "height"), ModifierId @@ field[String](c, "id"))
    }
    val node = network.nodeSettings.copy(
      checkpoint = checkpoint,
      keepVersions = request.hcursor.get[Int]("keepVersions").getOrElse(network.nodeSettings.keepVersions))
    val history = ErgoHistory.readOrGenerate(network.copy(nodeSettings = node))(null)
    try {
      val steps = field[Seq[Json]](request, "steps").map { step =>
        val error = step.hcursor.get[String]("append").toOption match {
          case Some(bytes) => history.append(HeaderSerializer.parseBytes(hex(bytes))).failed.toOption
          case None =>
            val nothing = ProgressInfo[BlockSection](None, Seq.empty, Seq.empty, Seq.empty)(ScorexEncoder.default)
            val header = history.typedModifierById[Header](ModifierId @@ field[String](step, "invalidate")).get
            history.reportModifierIsInvalid(header, nothing).get
            None
        }
        val best = history.bestHeaderIdOpt
        Json.obj(
          "rule" -> error.map(headerRule).asJson,
          "recoverable" -> error.map { case e: ModifierError => !e.isFatal }.asJson,
          "best" -> best.asJson,
          "score" -> best.flatMap(id => history.scoreOf(id)).map(_.toString).asJson
        )
      }
      Json.obj(
        "steps" -> steps.asJson,
        "chain" -> (1 to history.headersHeight).map(h => history.bestHeaderIdAtHeight(h)).asJson
      )
    } finally history.closeStorage()
  }

  /** The rule that a header breaks. Errors name it only by the start of their message. */
  private def headerRule(error: Throwable): Short = error match {
    case _: ParentHeaderNotFoundError => ValidationRules.hdrParent
    case e: ModifierError =>
      ((200 to 216).map(_.toShort) :+ ValidationRules.alreadyApplied)
        .filter(ValidationRules.rulesSpec.contains)
        .find(id => e.message.startsWith(ValidationRules.errorMessage(id, "", e.modifierId, e.modifierTypeId)))
        .get
    case e => throw e
  }

  // ---- inputs

  /** A mistake in a request, as opposed to an input that the node rejects. It stops the oracle. */
  private class BadRequest(message: String) extends IllegalArgumentException(message)

  /** A transaction with the boxes it reads and the state it is validated against. */
  private case class Spend(tx: ErgoTransaction,
                           inputs: IndexedSeq[ErgoBox],
                           dataInputs: IndexedSeq[ErgoBox],
                           epoch: Extension,
                           context: ErgoStateContext)

  private object Spend {
    def apply(request: Json): Spend = {
      val network = chain(field[String](request, "network"))
      // Newest first. The first header is that of the block containing the transaction.
      val headers = field[Seq[Json]](request, "headers").map(h => orThrow(h.as[Header]))
      // The first block of a voting epoch carries every parameter in its extension.
      val epoch = orThrow(field[Json](request, "epochExtension").as[Extension])
      val epochHeight = headers.head.height / network.voting.votingLength * network.voting.votingLength
      val context = new ErgoStateContext(
        headers,
        None,
        network.genesisStateDigest,
        Parameters.parseExtension(epochHeight, epoch).get,
        ErgoValidationSettings.parseExtension(epoch).get,
        VotingData.empty
      )(network)
      val tx = orThrow(field[Json](request, "transaction").as[ErgoTransaction])
      // The node looks boxes up by id and validateStateful relies on that. A missing box is a valid
      // request, because the node checks for it.
      def boxes(name: String, ids: Seq[ErgoBox.BoxId]): IndexedSeq[ErgoBox] = {
        val found = field[Seq[Json]](request, name).map(b => orThrow(b.as[ErgoBox])).toIndexedSeq
        found.zip(ids).foreach { case (box, id) =>
          if (!box.id.sameElements(id))
            throw new BadRequest(s"$name has box ${Algos.encode(box.id)} where the transaction uses ${Algos.encode(id)}")
        }
        found
      }
      Spend(
        tx,
        boxes("inputs", tx.inputs.map(_.boxId)),
        boxes("dataInputs", tx.dataInputs.map(_.boxId)),
        epoch,
        context
      )
    }
  }

  private def config(network: String): Config =
    ConfigFactory.defaultOverrides()
      .withFallback(ConfigFactory.parseResources(s"$network.conf"))
      .withFallback(ConfigFactory.parseResources("application.conf"))
      .withFallback(ConfigFactory.defaultReference())
      .resolve()

  // The default checkpoint would skip transaction validation below its height, and the default
  // header age limit would refuse the sections of old blocks.
  private def settings(network: String, dir: Path): ErgoSettings = {
    val result = ErgoSettingsReader.fromConfig(
      config(network)
        .withoutPath("ergo.node.checkpoint")
        .withValue("ergo.node.headerChainDiff", ConfigValueFactory.fromAnyRef(10000000))
        .withValue("ergo.directory", ConfigValueFactory.fromAnyRef(dir.toString))
    )
    // Reading settings applies the configured log level.
    silenceLogs()
    result
  }

  /** Arithmetic in the binary field of challenges. */
  private def fieldArithmetic(request: Json): Json = {
    val coefficients = hex(field[String](request, "coefficients"))
    val a = new GF2_192(hex(field[String](request, "a")))
    val b = new GF2_192(hex(field[String](request, "b")))
    val product, inverse = new GF2_192
    GF2_192.mul(product, a, b)
    GF2_192.invert(inverse, a)
    val polynomial = GF2_192_Poly.fromByteArray(a.toByteArray, coefficients)
    Json.obj(
      "product" -> Algos.encode(product.toByteArray).asJson,
      "inverse" -> Algos.encode(inverse.toByteArray).asJson,
      "values" -> field[Seq[Int]](request, "at").map(x => Algos.encode(polynomial.evaluate(x.toByte).toByteArray)).asJson
    )
  }

  /** Verifies a proof of a proposition, which is what a script reduces to. */
  private def proof(request: Json): Json = {
    val proposition = SigmaBoolean.serializer.fromBytes(hex(field[String](request, "proposition")))
    val interpreter = ErgoInterpreter(MainnetLaunchParameters)
    val valid = interpreter.verifySignature(
      proposition, hex(field[String](request, "message")), hex(field[String](request, "proof")))(null)
    Json.obj("valid" -> valid.asJson, "cost" -> Interpreter.estimateCryptoVerifyCost(proposition).value.asJson)
  }

  private def attempt(result: => Json): Json =
    Try(result).recover {
      case e if !e.isInstanceOf[BadRequest] =>
        // Object addresses differ from run to run.
        val message = String.valueOf(e.getMessage).replaceAll("@[0-9a-f]+", "")
          .replaceAll("Lambda\\$[0-9]+/0x[0-9a-f]+", "Lambda")
        Json.obj("error" -> s"${e.getClass.getSimpleName}: $message".asJson)
    }.get

  private def field[T: Decoder](json: Json, name: String): T = orThrow(json.hcursor.get[T](name))

  private def orThrow[T](result: Either[Throwable, T]): T = result.fold(throw _, identity)

  private def encode[T](serializer: ReferenceSerializer[T], value: T): String = {
    val writer = new VLQByteBufferWriter(new ByteArrayBuilder())
    serializer.serialize(value, writer)
    Algos.encode(writer.result().toBytes)
  }

  private def hex(s: String): Array[Byte] = Algos.decode(s).get
}
