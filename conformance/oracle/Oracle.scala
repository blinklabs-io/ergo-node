import java.math.BigInteger
import java.nio.ByteBuffer
import java.nio.file.{Files, Path}

import ch.qos.logback.classic.{Level, Logger}
import com.typesafe.config.{Config, ConfigFactory, ConfigRenderOptions, ConfigValueFactory}
import io.circe.{Decoder, Json}
import io.circe.parser.parse
import io.circe.syntax._
import org.ergoplatform.{ErgoBox, Version}
import org.ergoplatform.http.api.ApiCodecs
import org.ergoplatform.modifiers.{BlockSection, ErgoFullBlock}
import org.ergoplatform.modifiers.history.{ADProofs, ADProofsSerializer, BlockTransactionsSerializer}
import org.ergoplatform.modifiers.history.extension.{Extension, ExtensionSerializer}
import org.ergoplatform.modifiers.history.header.{Header, HeaderSerializer}
import org.ergoplatform.modifiers.mempool.{ErgoTransaction, ErgoTransactionSerializer}
import org.ergoplatform.nodeView.ErgoContext
import org.ergoplatform.nodeView.history.ErgoHistory
import org.ergoplatform.nodeView.state.{ErgoState, ErgoStateContext, UtxoState, VotingData}
import org.ergoplatform.sdk.wallet.protocol.context.TransactionContext
import org.ergoplatform.settings.{Algos, ErgoSettings, ErgoSettingsReader, ErgoValidationSettings, Parameters, ValidationRules}
import org.ergoplatform.wallet.boxes.ErgoBoxSerializer
import org.ergoplatform.wallet.interpreter.ErgoInterpreter
import org.ergoplatform.wallet.protocol.context.InputContext
import org.slf4j.LoggerFactory
import scorex.crypto.authds.LeafData
import scorex.crypto.authds.merkle.serialization.BatchMerkleProofSerializer
import scorex.crypto.hash.{CryptographicHash, Digest32, Sha256}
import scorex.util.ByteArrayBuilder
import scorex.util.serialization.{Reader, Serializer, VLQByteBufferReader, VLQByteBufferWriter, Writer}
import sigma.VersionContext
import sigma.ast.{DeserializationSigmaBuilder, MethodsContainer, SType}
import sigma.crypto.CryptoFacade
import sigma.data.SigmaBoolean
import sigma.serialization.{ConstantSerializer, ErgoTreeSerializer, GroupElementSerializer, SigmaSerializer, ValueSerializer}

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
    scala.io.Source.stdin.getLines().filter(_.trim.nonEmpty).foreach { line =>
      val request = orThrow(parse(line))
      val name = field[String](request, "name")
      val result = field[String](request, "op") match {
        case "params"      => params()
        case "read"        => read(request)
        case "group"       => attempt(group(request))
        case "parse"       => attempt(parseObject(request))
        case "script"      => attempt(script(request))
        case "transaction" => attempt(transaction(request))
        case "blocks"      => blocks(request)
        case "hash"        => hash(request)
        case "merkle"      => merkle(request)
        case "merkleProof" => attempt(merkleProof(request))
        case "sections"    => sections(request)
        case "methods"     => methods(request)
        case op            => throw new IllegalArgumentException(s"$name: unknown op $op")
      }
      println(result.deepMerge(Json.obj("name" -> name.asJson)).noSpaces)
    }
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
      val chain = settings(field[String](request, "network"), Path.of("/nonexistent")).chainSettings
      // Newest first. The first header is that of the block containing the transaction.
      val headers = field[Seq[Json]](request, "headers").map(h => orThrow(h.as[Header]))
      // The first block of a voting epoch carries every parameter in its extension.
      val epoch = orThrow(field[Json](request, "epochExtension").as[Extension])
      val epochHeight = headers.head.height / chain.voting.votingLength * chain.voting.votingLength
      val context = new ErgoStateContext(
        headers,
        None,
        chain.genesisStateDigest,
        Parameters.parseExtension(epochHeight, epoch).get,
        ErgoValidationSettings.parseExtension(epoch).get,
        VotingData.empty
      )(chain)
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

  private def attempt(result: => Json): Json =
    Try(result).recover {
      case e if !e.isInstanceOf[BadRequest] =>
        // Object addresses differ from run to run.
        val message = String.valueOf(e.getMessage).replaceAll("@[0-9a-f]+", "")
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
